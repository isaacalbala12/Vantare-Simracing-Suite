package rights

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

const (
	gameGrace = time.Hour
	clockSkew = license.ClockSkewSeconds * time.Second
	// wallNoise es el desfase entre la hora de Windows y la efectiva que aún es
	// ruido entre relojes y no se refleja en las fechas publicadas.
	wallNoise = time.Second
)

var lastInstant = time.Date(9999, time.December, 31, 23, 59, 59, 999_999_999, time.UTC)

type Clock struct {
	LastSeen         *time.Time `json:"last_seen"`
	LatestIssued     *time.Time `json:"latest_issued"`
	InvalidatedAfter *time.Time `json:"invalidated_after"`
	LastWall         *time.Time `json:"last_wall"`
	ForwardMillis    int64      `json:"forward_millis" strict:"default"`
}

type SessionIdentity struct {
	Simulator string `json:"simulator"`
	Track     string `json:"track"`
	Kind      string `json:"kind"`
	Started   string `json:"started"`
}

type grantDeadline struct {
	key string
	end time.Time
}

func (d grantDeadline) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]any{d.key, d.end})
}

func (d *grantDeadline) UnmarshalJSON(data []byte) error {
	var tuple [2]json.RawMessage
	if err := license.DecodeStrict(data, &tuple); err != nil {
		return err
	}
	if err := license.DecodeStrict(tuple[0], &d.key); err != nil {
		return err
	}
	var end jsonx.DateTime
	err := license.DecodeStrict(tuple[1], &end)
	d.end = end.Time
	return err
}

// UnmarshalJSON lee las fechas como serde y rechaza, como él, un `-0` entero.
func (c *Clock) UnmarshalJSON(data []byte) error {
	var saved struct {
		LastSeen         *jsonx.DateTime `json:"last_seen"`
		LatestIssued     *jsonx.DateTime `json:"latest_issued"`
		InvalidatedAfter *jsonx.DateTime `json:"invalidated_after"`
		LastWall         *jsonx.DateTime `json:"last_wall"`
		ForwardMillis    json.RawMessage `json:"forward_millis" strict:"default"`
	}
	if err := license.DecodeStrict(data, &saved); err != nil {
		return err
	}
	at := func(d *jsonx.DateTime) *time.Time {
		if d == nil {
			return nil
		}
		return &d.Time
	}
	*c = Clock{at(saved.LastSeen), at(saved.LatestIssued), at(saved.InvalidatedAfter), at(saved.LastWall), 0}
	switch string(saved.ForwardMillis) {
	case "":
		return nil
	case "-0", "null":
		return services.ErrStorage
	}
	return json.Unmarshal(saved.ForwardMillis, &c.ForwardMillis)
}

type game struct {
	Session   uint64           `json:"session"`
	Identity  *SessionIdentity `json:"identity"`
	Subject   string           `json:"subject"`
	Device    string           `json:"device"`
	Eligible  []string         `json:"eligible"`
	Deadlines []grantDeadline  `json:"deadlines" strict:"default"`
	EnteredAt jsonx.DateTime   `json:"entered_at"`
}

type savedAuthority struct {
	Version     uint8 `json:"version"`
	Clock       Clock `json:"clock"`
	Game        *game `json:"game"`
	Invalidated bool  `json:"invalidated"`
}

type Authority struct {
	clock            Clock
	verified         *Verified
	game             *game
	confirmedGame    bool
	invalidated      bool
	recoveryRequired bool
	// El tiempo efectivo es anchor más el reloj monótono. La hora de Windows solo
	// pone el ancla al arrancar y la del servidor, al renovar en línea.
	anchor     time.Time
	anchorTick time.Duration
	anchored   bool
	wall       time.Time // la última hora de Windows vista, para publicar fechas
}

func Restore(store *license.Store, atMillis int64) (*Authority, error) {
	// Any content, readable or not, keeps the recovery guard.
	marker, err := store.ReadWith("authority-recovery", func([]byte) error { return nil })
	if err != nil {
		return nil, err
	}
	var saved savedAuthority
	read, err := store.ReadWith("authority", func(data []byte) error {
		return license.DecodeStrict(data, &saved)
	})
	if err != nil {
		return nil, err
	}
	damaged := read != license.Missing && (read != license.Value || saved.Version != 1 ||
		saved.Clock.ForwardMillis < 0 || saved.Clock.ForwardMillis > clockSkew.Milliseconds())
	recovery := marker != license.Missing
	if read == license.Missing || damaged {
		if !recovery {
			binding := license.Missing
			if !damaged {
				binding, err = store.ReadWith("binding", checkJSON)
				if err != nil {
					return nil, err
				}
			}
			if damaged || binding != license.Missing {
				if err := store.Save("authority-recovery", true); err != nil {
					return nil, err
				}
				recovery = true
			}
		}
		if damaged {
			if atMillis < 0 {
				return nil, services.ErrClock
			}
			if err := store.QuarantineDated("authority", uint64(atMillis)); err != nil {
				return nil, err
			}
		}
		saved = savedAuthority{Version: 1, Invalidated: true}
	}
	a := &Authority{clock: saved.Clock, game: saved.Game, invalidated: saved.Invalidated || recovery, recoveryRequired: recovery}
	if recovery {
		a.game = nil
	}
	if damaged {
		if err := a.Persist(store); err != nil {
			return nil, err
		}
		fmt.Fprintln(os.Stderr, AuthorityUnreadable.Diagnostic())
	}
	return a, nil
}

func checkJSON(data []byte) error {
	if !utf8.Valid(data) || !json.Valid(data) {
		return services.ErrCorrupt
	}
	return nil
}

func (a *Authority) savedWall() *time.Time {
	if a.clock.LastWall != nil {
		return a.clock.LastWall
	}
	return a.clock.LastSeen
}

// wallRolledBack solo juzga el arranque: con el tiempo ya anclado manda el reloj
// monótono y la hora de Windows no puede quitar ni dar un segundo.
func (a *Authority) wallRolledBack(wall time.Time) bool {
	last := a.savedWall()
	return !a.anchored && last != nil && wall.Before(last.Add(-clockSkew))
}

func (a *Authority) NeedsOnlineRecovery(wall time.Time) bool {
	return a.recoveryRequired || a.wallRolledBack(wall)
}

func (a *Authority) RecoveryState(wall time.Time) (ipc.AccessState, bool) {
	if mark := a.clock.InvalidatedAfter; mark != nil && !a.CredentialCurrent() {
		// La frontera es contra la hora de Windows, no contra lo que ya ha corrido.
		boundary := mark.Add(-time.Duration(a.clock.ForwardMillis) * time.Millisecond)
		if wall.Before(boundary) {
			until := uint64(math.MaxUint64)
			if boundary.UnixMilli() >= 0 {
				until = uint64(boundary.UnixMilli())
			}
			return ipc.AccessState{Kind: ipc.AccessStateClockBehind, UntilMs: until}, true
		}
	}
	if a.NeedsOnlineRecovery(wall) {
		return ipc.AccessState{Kind: ipc.AccessStateRecoveryRequired}, true
	}
	return ipc.AccessState{}, false
}

func (a *Authority) observe(wall time.Time, tick time.Duration) (time.Time, error) {
	wall = wall.Round(0)
	if a.wallRolledBack(wall) || tick < 0 || a.anchored && tick < a.anchorTick {
		return time.Time{}, services.ErrClock
	}
	forward := time.Duration(a.clock.ForwardMillis) * time.Millisecond
	var now time.Time
	if a.anchored {
		now = a.anchor.Add(tick - a.anchorTick)
	} else {
		now = wall.Add(forward)
	}
	if a.clock.LastSeen != nil {
		now = later(now, *a.clock.LastSeen)
	}
	if !a.anchored {
		a.anchor, a.anchorTick, a.anchored = now, tick, true
	}
	// Lo guardado avanza con el tiempo efectivo, no con los saltos de Windows, y
	// nunca baja: tolerar un retroceso no permite encadenarlos.
	mark := now.Add(-forward)
	if a.clock.LastWall != nil {
		mark = later(mark, *a.clock.LastWall)
	}
	a.clock.LastWall, a.clock.LastSeen, a.wall = &mark, &now, wall
	return now, nil
}

func later(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

func (a *Authority) blocked(v *Verified) bool {
	return a.clock.InvalidatedAfter != nil && !v.issuedAt.After(*a.clock.InvalidatedAfter)
}

func (a *Authority) older(v *Verified) bool {
	return a.clock.LatestIssued != nil && v.issuedAt.Before(*a.clock.LatestIssued)
}

func (a *Authority) Install(v *Verified, wall time.Time, tick time.Duration) error {
	if a.recoveryRequired {
		return services.ErrDenied
	}
	now, err := a.observe(wall, tick)
	if err != nil {
		return err
	}
	if a.blocked(v) {
		return services.ErrDenied
	}
	ahead := v.issuedAt.Sub(now)
	if ahead > clockSkew || a.older(v) {
		return services.ErrClock
	}
	if ahead > 0 {
		offset := a.clock.ForwardMillis + ahead.Milliseconds()
		if offset > clockSkew.Milliseconds() {
			return services.ErrClock
		}
		a.clock.ForwardMillis = offset
		a.clock.LastSeen = &v.issuedAt
		a.anchor, a.anchorTick = v.issuedAt, tick
	}
	a.clock.LatestIssued = &v.issuedAt
	if a.game != nil && (a.game.Subject != v.subject || a.game.Device != v.device) {
		a.LeaveGame()
	}
	a.verified, a.invalidated = v, false
	return nil
}

// InstallOnline only accepts a freshly completed authenticated renewal. Una
// credencial firmada después de la última pone el reloj en la hora del servidor,
// esté lo guardado donde esté; la sesión de pista y su gracia no se tocan.
func (a *Authority) InstallOnline(v *Verified, wall time.Time, tick time.Duration) error {
	wall = wall.Round(0)
	skew := v.issuedAt.Sub(wall)
	if skew < -clockSkew || skew > clockSkew || a.older(v) || tick < 0 {
		return services.ErrClock
	}
	newer := a.clock.LatestIssued == nil || v.issuedAt.After(*a.clock.LatestIssued)
	// Una frontera de cierre de sesión más allá de la hora del servidor se puso
	// con un reloj adelantado: vuelve a la última credencial que se revocó.
	bogus := newer && a.clock.InvalidatedAfter != nil && a.clock.InvalidatedAfter.After(v.issuedAt.Add(clockSkew))
	if a.blocked(v) && !bogus {
		return services.ErrDenied
	}
	if !newer && !a.NeedsOnlineRecovery(wall) {
		return a.Install(v, wall, tick)
	}
	if bogus {
		a.clock.InvalidatedAfter = a.clock.LatestIssued
	}
	issued := v.issuedAt
	mark := wall
	a.clock.LastSeen, a.clock.LastWall = &issued, &mark
	a.clock.ForwardMillis = max(0, issued.Sub(wall)).Milliseconds()
	a.anchor, a.anchorTick, a.anchored, a.wall = issued, tick, true, wall
	a.recoveryRequired = false
	return a.Install(v, wall, tick)
}

func (a *Authority) EnterGameIdentified(session uint64, identity *SessionIdentity, enteredAt, wall time.Time, tick time.Duration) error {
	now, err := a.observe(wall, tick)
	if err != nil {
		return err
	}
	// La entrada llega en hora de Windows: se pasa al tiempo efectivo por su
	// antigüedad, para que atrasar el reloj no la coloque antes de una caducidad.
	enteredAt = now.Add(enteredAt.Sub(wall.Round(0)))
	if enteredAt.After(now) {
		return services.ErrClock
	}
	if a.invalidated {
		return services.ErrDenied
	}
	if identity != nil {
		for _, part := range []string{identity.Simulator, identity.Track, identity.Kind, identity.Started} {
			if strings.TrimSpace(part) == "" || len(part) > 512 {
				return services.ErrProtocol
			}
		}
	}
	if !a.confirmedGame && (a.game == nil || a.game.Identity == nil || identity == nil || *a.game.Identity != *identity) {
		a.LeaveGame()
	}
	v := a.verified
	if v == nil {
		return services.ErrInvalidCredential
	}
	if g := a.game; g != nil {
		sameIdentity := g.Identity == nil && identity == nil || g.Identity != nil && identity != nil && *g.Identity == *identity
		if a.confirmedGame && (g.Session != session || !sameIdentity) || g.Subject != v.subject || g.Device != v.device {
			return services.ErrConflict
		}
		g.Session, a.confirmedGame = session, true
		return nil
	}
	g := &game{Session: session, Subject: v.subject, Device: v.device, EnteredAt: jsonx.DateTime{Time: enteredAt}, Eligible: []string{}, Deadlines: []grantDeadline{}}
	if identity != nil {
		id := *identity
		g.Identity = &id
	}
	if !v.issuedAt.After(enteredAt) {
		for _, grant := range v.grants {
			if grant.ExpiresAt == nil || enteredAt.Before(*grant.ExpiresAt) {
				g.Eligible = append(g.Eligible, grant.Key)
				if grant.ExpiresAt != nil {
					// JSON no escribe años de cinco cifras: la gracia se queda en el último instante.
					end := grant.ExpiresAt.Add(gameGrace).UTC()
					if end.After(lastInstant) {
						end = lastInstant
					}
					g.Deadlines = append(g.Deadlines, grantDeadline{grant.Key, end})
				}
			}
		}
	}
	a.game, a.confirmedGame = g, true
	return nil
}

func (a *Authority) LeaveGame() {
	a.game, a.confirmedGame = nil, false
}

func (a *Authority) CredentialCurrent() bool { return !a.invalidated && a.verified != nil }

// localDeadline pasa una fecha a la hora que marca Windows ahora: quien la lee
// la compara con su reloj, y un salto no puede hacerle cortar antes.
func (a *Authority) localDeadline(deadline time.Time) time.Time {
	offset := time.Duration(a.clock.ForwardMillis) * time.Millisecond
	if a.anchored && a.clock.LastSeen != nil {
		if now := a.clock.LastSeen.Sub(a.wall); (now - offset).Abs() > wallNoise {
			offset = now
		}
	}
	return later(deadline.Add(-offset), time.Unix(0, 0))
}

func (a *Authority) graceDeadline(grant Grant) (time.Time, bool) {
	if a.confirmedGame && a.game != nil && a.game.EnteredAt.Before(*grant.ExpiresAt) &&
		slices.Contains(a.game.Eligible, grant.Key) {
		for _, deadline := range a.game.Deadlines {
			if deadline.key == grant.Key {
				return deadline.end, true
			}
		}
	}
	return time.Time{}, false
}

func (a *Authority) deadline(rights []string, grace bool) *time.Time {
	if a.verified == nil {
		return nil
	}
	var first *time.Time
	for _, grant := range a.verified.grants {
		if grant.ExpiresAt == nil || !slices.Contains(rights, grant.Key) {
			continue
		}
		end := *grant.ExpiresAt
		if grace {
			if extended, ok := a.graceDeadline(grant); ok {
				end = later(end, extended)
			}
		}
		if first == nil || end.Before(*first) {
			first = &end
		}
	}
	if first != nil {
		local := a.localDeadline(*first)
		return &local
	}
	return nil
}

func (a *Authority) SignedDeadline(rights []string) *time.Time { return a.deadline(rights, false) }
func (a *Authority) NextDeadline(rights []string) *time.Time   { return a.deadline(rights, true) }

func (a *Authority) InGrace(rights []string) bool {
	if a.verified != nil && a.clock.LastSeen != nil {
		for _, grant := range a.verified.grants {
			if slices.Contains(rights, grant.Key) && grant.ExpiresAt != nil && !a.clock.LastSeen.Before(*grant.ExpiresAt) {
				return true
			}
		}
	}
	return false
}

func (a *Authority) Invalidate(wall time.Time, tick time.Duration) {
	wall = wall.Round(0)
	a.invalidated, a.verified = true, nil
	a.LeaveGame()
	// La frontera sale de lo visto antes de esta orden, no de lo que avance ella.
	seen := a.clock.LastSeen
	if now, err := a.observe(wall, tick); err == nil {
		wall = now // la hora efectiva, no la que diga Windows en este momento
	}
	for _, mark := range []*time.Time{seen, a.clock.LastWall, a.clock.InvalidatedAfter} {
		if mark != nil {
			wall = later(wall, *mark)
		}
	}
	a.clock.InvalidatedAfter = &wall
}

func (a *Authority) Rights(wall time.Time, tick time.Duration) ([]string, error) {
	now, err := a.observe(wall, tick)
	if err != nil {
		return nil, err
	}
	rights := []string{}
	if a.invalidated {
		return rights, nil
	}
	if a.verified == nil {
		return nil, services.ErrInvalidCredential
	}
	for _, grant := range a.verified.grants {
		if grant.ExpiresAt == nil || now.Before(*grant.ExpiresAt) {
			rights = append(rights, grant.Key)
		} else if end, ok := a.graceDeadline(grant); ok && now.Before(end) {
			rights = append(rights, grant.Key)
		}
	}
	return rights, nil
}

func (a *Authority) Persist(store *license.Store) error { return a.snapshot()(store) }

// snapshot copia lo que se guarda, para escribirlo sin el cerrojo del dueño.
// Los punteros y las listas compartidos no se modifican una vez creados.
func (a *Authority) snapshot() func(*license.Store) error {
	saved, recovery := savedAuthority{1, a.clock, nil, a.invalidated}, a.recoveryRequired
	if a.game != nil {
		copied := *a.game
		if copied.Deadlines == nil {
			copied.Deadlines = []grantDeadline{}
		}
		saved.Game = &copied
	}
	return func(store *license.Store) error {
		if err := store.Save("authority", saved); err != nil {
			return err
		}
		if !recovery {
			return store.Remove("authority-recovery")
		}
		return nil
	}
}
