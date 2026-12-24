package rights

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

type Devices struct {
	Legacy string
}

type binding struct {
	Version    uint8  `json:"version"`
	Credential string `json:"credential"`
	Subject    string `json:"subject"`
	Device     string `json:"device"`
}

// Owner is serialized by the host. A durable install need only retain the
// subject and the verified grants, so the signed document can be discarded.
type Owner struct {
	// En el núcleo, disk escribe aparte y state es el cerrojo del anfitrión, que
	// se suelta mientras una orden espera al disco. Sin disk se escribe en el sitio.
	disk              *writer
	state             sync.Locker
	store             *license.Store
	verifier          *Verifier
	authority         *Authority
	devices           Devices
	boundSubject      string
	accountGeneration ipc.AccountGeneration
	game              uint64
	hasGame           bool
	policy            ipc.Policy
	denial            string
	denied            bool // hay una denegación que aún no ha pasado por publishPolicy
	// admitted: esta sesión de pista ya tenía acceso; un almacén que falla no se
	// lo quita hasta que salga.
	admitted bool
	// unconfirmed: al abrir no se pudo escribir; no hay acceso hasta que una
	// marca llegue a disco.
	unconfirmed bool
	failing     *time.Duration // sin disk: tick del primer fallo seguido
	complained  bool
	// revoking: hay una revocación que aún no está en disco; se reintenta hasta
	// que quede, y revocation es el intento en vuelo.
	revoking    bool
	revocation  <-chan error
	revocations uint64
}

// WallNow drops the monotonic reading: rollback detection must compare the
// wall clock, which Go would otherwise ignore between two readings.
func WallNow() time.Time { return time.Now().Round(0).UTC() }

func OpenOwner(root, keys string, devices Devices, epoch uint64, now time.Time) (*Owner, error) {
	return openWithGeneration(root, keys, devices, epoch, now, newAccountGeneration)
}

func openWithGeneration(root, keys string, devices Devices, epoch uint64, now time.Time, generate func() (ipc.AccountGeneration, error)) (*Owner, error) {
	return openAt(root, keys, devices, epoch, now, 0, generate)
}

// openAt fecha la apertura con el mismo reloj monótono que las publicaciones:
// reabrir tarde no puede adelantar el tiempo efectivo.
func openAt(root, keys string, devices Devices, epoch uint64, now time.Time, tick time.Duration, generate func() (ipc.AccountGeneration, error)) (*Owner, error) {
	store, err := license.OpenStore(root, "core-rights-v1")
	if err != nil {
		return nil, err
	}
	o, err := restoreOwner(store, keys, devices, epoch, now, tick, generate)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	return o, nil
}

func restoreOwner(store *license.Store, keys string, devices Devices, epoch uint64, now time.Time, tick time.Duration, generate func() (ipc.AccountGeneration, error)) (*Owner, error) {
	authority, err := Restore(store, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	var verifier *Verifier
	if keys != "" {
		verifier, err = PublicKeys(keys)
		if err != nil {
			return nil, err
		}
	}
	state, recovering := authority.RecoveryState(now)
	if !recovering {
		state = ipc.AccessState{Kind: ipc.AccessStateNoCredential}
	}
	policy := ipc.Denied(state)
	policy.Epoch = epoch
	generation, _ := generate()
	o := &Owner{store: store, verifier: verifier, authority: authority, devices: devices, accountGeneration: generation, policy: policy}

	var b binding
	var formatErr error
	read, err := store.ReadWith("binding", func(data []byte) error {
		if err := checkJSON(data); err != nil {
			return err
		}
		formatErr = license.DecodeStrict(data, &b)
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch {
	case read == license.Missing:
		o.authority.LeaveGame()
		return o, nil
	case read == license.Damaged:
		return o, o.quarantineBinding(Unreadable, now)
	case formatErr != nil || b.Version != 1:
		return o, o.quarantineBinding(UnsupportedFormat, now)
	case verifier == nil:
		return nil, services.ErrUnconfigured
	}
	credential, err := verifier.DecodeCached(b.Credential)
	if err != nil {
		return o, o.quarantineBinding(cacheIssue(err), now)
	}
	proof, err := o.verify(b.Credential, &credential)
	switch {
	case err == services.ErrInvalidCredential, err == services.ErrTooLarge,
		err == nil && (proof.subject != b.Subject || proof.device != b.Device):
		return o, o.quarantineBinding(InvalidSignature, now)
	case err != nil:
		return nil, err
	}
	if err := authority.Install(proof, now, tick); err != nil {
		if err == services.ErrDenied || err == services.ErrClock {
			return o, o.quarantineBinding(AuthorityRejected, now)
		}
		return nil, err
	}
	o.boundSubject = b.Subject
	if authority.Persist(store) != nil {
		o.unconfirmed = true
		authority.LeaveGame()
		fmt.Fprintln(os.Stderr, "license-cache-authority-persist-failed")
	}
	return o, nil
}

// commit escribe lo de una orden y espera. Se encola con el cerrojo tomado, así
// que ninguna marca posterior se le adelanta.
func (o *Owner) commit(write func() error) error {
	if o.disk == nil {
		return write()
	}
	done := o.disk.do(write)
	o.state.Unlock()
	defer o.state.Lock()
	return <-done
}

// persist guarda la marca de reloj de cada publicación y, si el almacén falla,
// dice desde cuándo.
func (o *Owner) persist(tick time.Duration) (behind time.Duration, err error) {
	if o.disk == nil {
		if err = o.authority.Persist(o.store); err == nil {
			o.failing = nil
		} else {
			if o.failing == nil {
				o.failing = &tick
			}
			behind = tick - *o.failing
		}
	} else {
		write := o.authority.snapshot()
		err = o.disk.mark(tick, func() error { return write(o.store) })
		behind, _ = o.disk.status(tick)
	}
	// Se anota una vez por avería.
	if err != nil && !o.complained {
		fmt.Fprintln(os.Stderr, "license-authority-persist-failed")
	}
	o.complained = err != nil
	return behind, err
}

func (o *Owner) Close() error {
	if o.disk != nil {
		o.disk.close()
		o.disk = nil
	}
	// Última oportunidad para lo revocado.
	if o.revoking && o.authority != nil && o.store != nil {
		_ = o.revocationWrite()()
	}
	o.boundSubject, o.accountGeneration = "", ""
	return o.store.Close()
}

func (o *Owner) AccountGeneration() (ipc.AccountGeneration, bool) {
	if o.boundSubject == "" || o.denial != "" || o.unconfirmed || o.accountGeneration == "" {
		return "", false
	}
	return o.accountGeneration, true
}

// AccountPerson es la huella estable de la cuenta vinculada, "" sin ella. A
// diferencia de la generación sobrevive a un reinicio; no vale para autorizar.
func (o *Owner) AccountPerson() string {
	if _, ok := o.AccountGeneration(); !ok {
		return ""
	}
	return services.ContentHash([]byte("vantare.account-person.v1\x00" + o.boundSubject))
}

func (o *Owner) quarantineBinding(issue CacheIssue, now time.Time) error {
	if o.verifier == nil {
		return services.ErrUnconfigured
	}
	if now.UnixMilli() < 0 {
		return services.ErrClock
	}
	if err := o.store.QuarantineDated("binding", uint64(now.UnixMilli())); err != nil {
		return err
	}
	o.authority.LeaveGame()
	fmt.Fprintln(os.Stderr, issue.Diagnostic())
	return nil
}

func (o *Owner) verify(text string, decoded *license.CredentialV1) (*Verified, error) {
	text = credentialText(text)
	if o.verifier == nil {
		return nil, services.ErrUnconfigured
	}
	if len(text) > maxCredential {
		return nil, services.ErrTooLarge
	}
	if o.devices.Legacy == "" {
		return nil, services.ErrUnconfigured
	}
	if decoded == nil {
		buffer := []byte(text)
		defer clear(buffer)
		decoded = new(license.CredentialV1)
		if json.Unmarshal(buffer, decoded) != nil {
			return nil, services.ErrInvalidCredential
		}
	}
	return o.verifier.V1(decoded, decoded.Claims.Subject, o.devices.Legacy)
}

func (o *Owner) Install(text string, now time.Time, tick time.Duration) error {
	return o.installFrom(text, now, tick, false)
}

// InstallOnline instala una renovación pedida después de la última revocación.
func (o *Owner) InstallOnline(text string, now time.Time, tick time.Duration) error {
	return o.installFrom(text, now, tick, true)
}

// installUnordered es una renovación de la que no se sabe cuándo se pidió: la
// frontera de cierre de sesión sigue valiendo.
func (o *Owner) installUnordered(text string, now time.Time, tick time.Duration) error {
	proof, err := o.verify(text, nil)
	if err == nil && o.authority.blocked(proof) {
		return services.ErrDenied
	}
	return o.InstallOnline(text, now, tick)
}

func (o *Owner) installFrom(text string, now time.Time, tick time.Duration, online bool) error {
	err := o.install(text, now, tick, online)
	switch err {
	case nil:
		o.denial = ""
	case services.ErrInvalidCredential, services.ErrTooLarge, services.ErrDenied, services.ErrClock, services.ErrExpired:
		// A rejected credential cannot revoke an already verified binding.
	default:
		// Renovar sin poder guardar no quita lo que ya había: manda el almacén.
		if o.boundSubject == "" || !errors.Is(err, services.ErrStorage) && !errors.Is(err, services.ErrTooLarge) {
			o.denial = ipc.AccessStateUnavailable
		}
	}
	if o.denial != "" {
		o.deny(o.denial)
	}
	return err
}

func (o *Owner) install(text string, now time.Time, tick time.Duration, online bool) error {
	proof, err := o.verify(text, nil)
	if err != nil {
		return err
	}
	if o.boundSubject != "" && o.boundSubject != proof.subject {
		return services.ErrDenied
	}
	issued := o.authority.clock.LatestIssued
	generation := o.accountGeneration
	if o.boundSubject == "" || generation == "" {
		generation, err = newAccountGeneration()
		if err != nil {
			return err
		}
	}
	if online {
		err = o.authority.InstallOnline(proof, now, tick)
	} else {
		err = o.authority.Install(proof, now, tick)
	}
	if err != nil {
		return err
	}
	saved, write := binding{1, text, proof.subject, proof.device}, o.authority.snapshot()
	// Lo firmado después sustituye a una revocación pendiente, y una revocación
	// que llegue mientras se escribe anula esta instalación.
	pending, revocations := o.revoking, o.revocations
	o.revoking, o.revocation = false, nil
	err = o.commit(func() error {
		if err := o.store.Save("binding", saved); err != nil {
			return err
		}
		return write(o.store)
	})
	if o.revocations != revocations {
		return services.ErrDenied
	}
	if err != nil {
		o.revoking = pending
		// En disco sigue la credencial anterior: las marcas no pueden dejarla
		// atrás o el siguiente arranque la apartaría.
		if o.boundSubject != "" && issued != nil {
			o.authority.clock.LatestIssued = issued
		}
		return err
	}
	o.boundSubject, o.accountGeneration, o.unconfirmed = proof.subject, generation, false
	return nil
}

// Invalidate quita el acceso en memoria antes de tocar el disco. Si no se puede
// escribir, queda pendiente y se reintenta en cada publicación.
func (o *Owner) Invalidate(now time.Time, tick time.Duration) error {
	return o.invalidate(now, tick, func() {})
}

// invalidate llama a publish con el acceso ya quitado, antes de esperar al disco.
func (o *Owner) invalidate(now time.Time, tick time.Duration, publish func()) error {
	o.accountGeneration, o.boundSubject, o.denial = "", "", ipc.AccessStateRevoked
	o.admitted, o.unconfirmed = false, false
	o.deny(o.denial)
	o.policy.Revision++
	o.policy.CheckedAtMs = uint64(max(0, now.UnixMilli()))
	publish()
	o.authority.Invalidate(now, tick)
	o.revocations++
	revocations := o.revocations
	o.revoking, o.revocation = true, nil
	err := o.commit(o.revocationWrite())
	if err == nil && o.revocations == revocations {
		o.revoking = false
	}
	return err
}

// revocationWrite borra la credencial aunque la marca no se pueda escribir.
func (o *Owner) revocationWrite() func() error {
	mark, store := o.authority.snapshot(), o.store
	return func() error {
		marked := mark(store)
		if err := store.Remove("binding"); err != nil {
			return err
		}
		return marked
	}
}

// retryRevocation va por delante de las marcas de reloj y no espera al disco.
func (o *Owner) retryRevocation() {
	switch {
	case !o.revoking:
	case o.disk == nil:
		o.revoking = o.revocationWrite()() != nil
	case o.revocation == nil:
		o.revocation = o.disk.do(o.revocationWrite())
	default:
		select {
		case err := <-o.revocation:
			o.revocation, o.revoking = nil, err != nil
		default:
		}
	}
}

func (o *Owner) AdvanceObservedSession(snapshot *domain.Snapshot, started string, enteredAt, now time.Time, tick time.Duration) (ipc.Policy, error) {
	return o.advance(viewOf(snapshot), sessionIdentity(snapshot, started), enteredAt, now, tick)
}

// view is what rights need from a snapshot, copied by value: the core rewrites
// the snapshot's memory on every publication.
type view struct {
	epoch     uint64
	session   domain.SessionID
	source    domain.SourceKind
	state     domain.SourceState
	simulator string
}

func viewOf(s *domain.Snapshot) view {
	return view{s.Epoch, s.State.Session.ID, s.Origin.Source.Kind, s.State.SourceState, s.Origin.Source.Simulator}
}

func (v view) live() bool {
	return v.source == domain.SourceKindLive && v.state == domain.SourceStateLive
}

func (o *Owner) advance(seen view, identity *SessionIdentity, enteredAt, now time.Time, tick time.Duration) (ipc.Policy, error) {
	live, source, state, session := seen.live(), seen.source, seen.state, uint64(seen.session)
	pausedSame := source == domain.SourceKindLive && state == domain.SourceStatePaused && o.hasGame && o.game == session
	// Una entrada sellada antes de que la hora de Windows retrocediera cuenta
	// como de ahora: no concede nada de más ni deja la carrera denegada.
	if enteredAt.After(now) {
		enteredAt = now
	}
	if live {
		if o.hasGame && o.game != session {
			o.authority.LeaveGame()
			o.admitted = false
		}
		if o.boundSubject != "" && o.denial == "" {
			if err := o.authority.EnterGameIdentified(session, identity, enteredAt, now, tick); err != nil {
				// La causa puede ser pasajera: se deniega esta publicación y la
				// siguiente lo vuelve a evaluar.
				if err == services.ErrConflict {
					o.authority.LeaveGame()
				}
				kind := ipc.AccessStateUnavailable
				if recovery, ok := o.authority.RecoveryState(now); ok {
					kind = recovery.Kind
				}
				o.deny(kind)
				text := err.Error()
				o.policy.Error = &text
				return ipc.Policy{}, err
			}
		}
		o.game, o.hasGame = session, true
	} else if source == domain.SourceKindReplay || state != domain.SourceStateStale && !pausedSame {
		if o.hasGame || source == domain.SourceKindReplay {
			o.authority.LeaveGame()
		}
		o.hasGame, o.admitted = false, false
	}
	return o.publishPolicy(live, now, tick)
}

func (o *Owner) publishPolicy(live bool, now time.Time, tick time.Duration) (ipc.Policy, error) {
	var rights []string
	var rightsErr error
	o.retryRevocation()
	if o.boundSubject != "" && o.denial == "" {
		if rights, rightsErr = o.authority.Rights(now, tick); rightsErr == nil {
			// Empezar exige haber podido escribir (al abrir o al instalar); un
			// fallo posterior no corta la sesión de pista y fuera da un margen.
			behind, err := o.persist(tick)
			if o.unconfirmed {
				written := err == nil
				if o.disk != nil {
					_, written = o.disk.status(tick)
				}
				o.unconfirmed = !written
			}
			if o.unconfirmed {
				rights = nil
			} else if err == errWriterPanicked || err != nil && !o.admitted && behind > storeMargin {
				rights, rightsErr = nil, err
			}
		}
	}
	valid := rightsErr == nil && o.denial == "" && !o.unconfirmed && o.authority.CredentialCurrent()
	o.admitted = o.admitted || o.hasGame && valid
	catalog := Access(rights)
	operational := slices.ContainsFunc(rights, func(key string) bool { return strings.HasPrefix(key, "vantare.operational.") })
	module := func(key string) bool {
		return valid && catalog.AllowsModule(key) &&
			(operational || catalog == ipc.CatalogAccessFounders || slices.Contains(rights, key))
	}
	decision := make([]string, 0, len(rights))
	for _, key := range rights {
		if affectsPolicy(key) {
			decision = append(decision, key)
		}
	}
	if o.policy.Revision == math.MaxUint64 {
		return ipc.Policy{}, services.ErrProtocol
	}
	o.policy.Revision++
	o.denied = false
	if now.UnixMilli() < 0 {
		return ipc.Policy{}, services.ErrClock
	}
	o.policy.CheckedAtMs = uint64(now.UnixMilli())
	state, recovering := o.authority.RecoveryState(now)
	switch {
	case recovering:
	case o.verifier == nil:
		state.Kind = ipc.AccessStateUnconfigured
	case rightsErr != nil:
		state.Kind = ipc.AccessStateUnavailable
	case o.unconfirmed:
		state.Kind = ipc.AccessStateUnavailable
	case o.denial != "":
		state.Kind = o.denial
	case o.boundSubject == "":
		state.Kind = ipc.AccessStateNoCredential
	case !valid:
		state.Kind = ipc.AccessStateExpired
	case o.authority.InGrace(decision):
		state.Kind = ipc.AccessStateGrace
	default:
		state.Kind = ipc.AccessStateActive
	}
	p := &o.policy
	p.State, p.Catalog, p.Live = state, catalog, live
	p.Engineer = module("vantare.module.engineer")
	p.Strategy = module("vantare.module.strategy")
	p.Analysis = module("vantare.module.analysis")
	p.Calendar = module("vantare.module.calendar")
	p.Tester = valid && operational
	p.Error = nil
	cause := rightsErr
	if cause == nil {
		if o.verifier == nil {
			cause = services.ErrUnconfigured
		} else if o.denial != "" || o.unconfirmed {
			cause = services.ErrDenied
		}
	}
	if cause != nil {
		text := cause.Error()
		p.Error = &text
	}
	signed, err := deadlineMillis(o.authority.SignedDeadline(decision))
	if err != nil {
		return ipc.Policy{}, err
	}
	effective, err := deadlineMillis(o.authority.NextDeadline(decision))
	if err != nil {
		return ipc.Policy{}, err
	}
	p.SignedUntilMs, p.GraceUntilMs = signed, nil
	if effective != nil && (signed == nil || *effective != *signed) {
		p.GraceUntilMs = effective
	}
	if rightsErr != nil {
		return ipc.Policy{}, rightsErr
	}
	return o.Policy(), nil
}

func deadlineMillis(end *time.Time) (*uint64, error) {
	if end == nil {
		return nil, nil
	}
	if end.UnixMilli() < 0 {
		return nil, services.ErrClock
	}
	value := uint64(end.UnixMilli())
	return &value, nil
}

func (o *Owner) deny(kind string) {
	denied := ipc.Denied(ipc.AccessState{Kind: kind})
	denied.Epoch, denied.Revision = o.policy.Epoch, o.policy.Revision
	denied.CheckedAtMs, denied.Live = o.policy.CheckedAtMs, o.policy.Live
	o.policy, o.denied = denied, true
}

func (o *Owner) Policy() ipc.Policy {
	p := o.policy
	p.SignedUntilMs = copyValue(p.SignedUntilMs)
	p.GraceUntilMs = copyValue(p.GraceUntilMs)
	p.Error = copyValue(p.Error)
	return p
}

func copyValue[T any](p *T) *T {
	if p == nil {
		return nil
	}
	copy := *p
	return &copy
}

func affectsPolicy(key string) bool {
	return strings.HasPrefix(key, "vantare.module.") || strings.HasPrefix(key, "vantare.operational.") ||
		key == "vantare.plan.pro" || key == "vantare.plan.founders" || key == "vantare.edition.launch_v1"
}

func sessionIdentity(snapshot *domain.Snapshot, started string) *SessionIdentity {
	simulator := snapshot.Origin.Source.Simulator
	track, trackOK := snapshot.State.Session.TrackName.Current()
	kind, kindOK := snapshot.State.Session.Kind.Current()
	if started == "" || simulator == domain.UnknownSimulator || !trackOK || !kindOK {
		return nil
	}
	var name string
	switch kind.Tag {
	case domain.SessionKindPractice:
		name = "practice"
	case domain.SessionKindQualifying:
		name = "qualifying"
	case domain.SessionKindRace:
		name = "race"
	case domain.SessionKindOther:
		name = "other:" + kind.Other
	}
	return &SessionIdentity{simulator, track, name, started}
}

func newAccountGeneration() (ipc.AccountGeneration, error) {
	var entropy [32]byte
	defer clear(entropy[:])
	if _, err := io.ReadFull(rand.Reader, entropy[:]); err != nil {
		return "", services.ErrStorage
	}
	return ipc.AccountGeneration(hex.EncodeToString(entropy[:])), nil
}
