//! Fusión pura (sin I/O) de una observación con el snapshot previo, más las
//! derivaciones que necesitan memoria entre fotos (combustible y delta).

use std::collections::HashSet;

use vantare_domain::{
    Car, CarId, Damage, Fuel, Gap, Observation, PitService, Player, Pose, Quality, Scope, Session,
    Snapshot, Source, SourceState, State, Telemetry, Weather, degrade,
};

use super::derive::derive;
use super::{delta, fuel, stint, trend};

/// Observación que el núcleo no admite: no se publica y la revisión no avanza.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Reject {
    /// Dos coches con el mismo id: las búsquedas por id serían ambiguas.
    DuplicateCar(CarId),
}

impl std::fmt::Display for Reject {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::DuplicateCar(id) => write!(f, "coche duplicado: {}", id.0),
        }
    }
}

impl std::error::Error for Reject {}

/// Valida, sanea, deriva y numera. Numeración única: `sequence` cuenta todo lo
/// que se publica (observaciones y bajadas a obsoleto) de uno en uno dentro de
/// una `epoch`; `origin` se conserva.
///
/// Fusión mínima: no arrastra valores del snapshot previo. Cada observación es
/// el estado completo que declara el adaptador, así que un cambio de
/// `session.id` (sesión nueva del mismo productor) no puede heredar nada.
#[cfg(test)]
pub(super) fn merge(
    previous: Option<&Snapshot>,
    observation: Observation,
    epoch: u64,
    trackers: &mut Trackers,
) -> Result<Snapshot, Reject> {
    merge_validated(previous, observation, epoch, trackers, true)
}

pub(super) fn merge_validated(
    previous: Option<&Snapshot>,
    observation: Observation,
    epoch: u64,
    trackers: &mut Trackers,
    validate: bool,
) -> Result<Snapshot, Reject> {
    let Observation { origin, mut state } = observation;
    if validate {
        #[cfg(feature = "paint-stats")]
        let _span = crate::profiling::begin(crate::profiling::Stage::Validation);
        let mut seen = HashSet::with_capacity(state.cars.len());
        if let Some(car) = state.cars.iter().find(|car| !seen.insert(car.id)) {
            return Err(Reject::DuplicateCar(car.id));
        }
        sanitize(&mut state);
    }
    {
        #[cfg(feature = "paint-stats")]
        let _span = crate::profiling::begin(crate::profiling::Stage::Derive);
        derive(&mut state);
        if state.source_state != SourceState::Paused {
            trackers.derive(origin.source, &mut state);
        }
    }
    let sequence = match previous {
        Some(previous) if previous.epoch == epoch => previous.sequence + 1,
        _ => 1,
    };
    Ok(Snapshot {
        epoch,
        sequence,
        origin,
        state,
    })
}

/// Derivaciones con memoria entre fotos: combustible y delta del jugador. El
/// estado no vive en `domain` porque no es una señal publicada, sino la
/// memoria de la derivación; lo posee el único escritor.
#[derive(Debug, Default)]
pub(super) struct Trackers {
    /// Fuente, sesión y coche de los datos acumulados.
    scope: Option<Scope>,
    fuel: fuel::Tracker,
    energy: fuel::Tracker,
    delta: delta::Tracker,
    stint: stint::Tracker,
    trend: trend::Tracker,
}

impl Trackers {
    pub(super) fn derive(&mut self, source: Source, state: &mut State) {
        if state.player.is_some() {
            let scope = Scope::of(source, state);
            if self.scope != Some(scope) {
                // Fuente, sesión o coche nuevos: nada es comparable.
                self.fuel.reset();
                self.energy.reset();
                self.delta.reset();
                self.stint.reset();
                self.trend.reset();
            }
            self.scope = Some(scope);
        }
        let State {
            cars,
            player,
            session,
            ..
        } = state;
        let Some(player) = player.as_mut() else {
            self.fuel.invalidate();
            self.energy.invalidate();
            self.delta.invalidate();
            return;
        };
        self.trend.derive(cars, player.car);
        let Some(car) = cars.iter().find(|car| car.id == player.car) else {
            self.fuel.invalidate();
            self.energy.invalidate();
            self.delta.invalidate();
            return;
        };
        self.fuel.derive(player, car);
        self.energy.derive_energy(player, car);
        self.delta.derive(player, car, session.track_length_m);
        delta::references(player, car, cars);
        self.stint.derive(player, car, session);
    }
}

/// Mismo contenido, siguiente revisión, con todo lo actual degradado a
/// obsoleto. Se publica cuando la fuente calla o se pierde.
pub(super) fn stale(previous: &Snapshot) -> Snapshot {
    let mut next = previous.clone();
    next.sequence += 1;
    degrade(&mut next.state);
    next.state.source_state = SourceState::Stale;
    next
}

/// Frontera de confianza: un `NaN` o infinito del simulador se vuelve ausente,
/// no se propaga a gaps, radar ni formato.
// Desestructuración exhaustiva: una señal nueva obliga a decidir su saneado.
fn sanitize(state: &mut State) {
    let State {
        source_state: _,
        driving_situation: _,
        capabilities: _,
        session,
        flags: _,
        cars,
        player,
    } = state;
    let Session {
        id: _,
        kind: _,
        state: _,
        elapsed_s,
        remaining_s,
        track_name: _,
        laps_remaining: _,
        laps_total: _,
        track_length_m,
        timing,
        weather,
    } = session;
    finite(elapsed_s);
    finite(remaining_s);
    finite(track_length_m);
    sanitize_session_timing(timing);
    sanitize_weather(weather);
    for car in cars {
        let Car {
            id: _,
            number: _,
            vehicle: _,
            driver: _,
            class: _,
            position: _,
            class_position: _,
            laps: _,
            last_lap_s,
            best_lap_s,
            estimated_lap_s,
            last_sectors_s,
            gap_leader,
            gap_ahead,
            gap_class_leader,
            gap_class_ahead,
            relative_s,
            relative_laps: _,
            lap_distance_m,
            lap_elapsed_s,
            current_sector: _,
            in_pits: _,
            pose,
            velocity_mps,
            pending_penalties: _, // u32: no hay NaN ni contador negativo.
            grid_position: _,
            pit_stops: _,
            tyre_compound: _,
            best_sectors_s,
            current_sectors_s,
            driver_rating: _,
            safety_rating,
            relative_trend_s_per_lap,
        } = car;
        finite(last_lap_s);
        finite(best_lap_s);
        keep_if(estimated_lap_s, |v| v.is_finite() && *v > 0.0);
        last_sectors_s.iter_mut().for_each(finite);
        best_sectors_s.iter_mut().for_each(finite);
        current_sectors_s.iter_mut().for_each(finite);
        keep_if(safety_rating, |v| {
            v.is_finite() && (0.0..=100.0).contains(v)
        });
        finite(relative_trend_s_per_lap);
        for gap in [gap_leader, gap_ahead, gap_class_leader, gap_class_ahead] {
            keep_if(gap, finite_gap);
        }
        finite(relative_s);
        nonnegative(lap_distance_m);
        nonnegative(lap_elapsed_s);
        keep_if(pose, |pose: &Pose| {
            [pose.x_m, pose.y_m, pose.yaw_rad]
                .iter()
                .all(|v| v.is_finite())
        });
        keep_if(velocity_mps, |v| {
            v.iter().all(|component| component.is_finite())
        });
    }
    if let Some(player) = player {
        sanitize_player(player);
    }
}

fn sanitize_session_timing(timing: &mut vantare_domain::SessionTiming) {
    let vantare_domain::SessionTiming {
        started_at_s,
        finished_at_s,
        scheduled_end_s,
        distance_to_start_line_m,
        next_starts_at_s,
        start_phase: _,
        next_kind: _,
    } = timing;
    for value in [
        started_at_s,
        finished_at_s,
        scheduled_end_s,
        distance_to_start_line_m,
        next_starts_at_s,
    ] {
        nonnegative(value);
    }
}

fn sanitize_player(player: &mut Player) {
    let Player {
        car: _,
        telemetry,
        fuel,
        damage,
        delta_best_s,
        pit_limiter_active: _, // bool: no requiere saneamiento numérico.
        pit_stop_stopped: _,
        pit_loss_s,
        pit_service,
        stint,
        delta_optimal_s,
        delta_leader_s,
        lap_invalid: _,   // bool: no requiere saneamiento numérico.
        live_strategy: _, // Este núcleo no la calcula.
    } = player;
    finite(delta_optimal_s);
    finite(delta_leader_s);
    let Telemetry {
        throttle,
        brake,
        clutch,
        steering,
        gear: _,
        speed_mps,
        engine_speed_rad_s,
    } = telemetry;
    for signal in [throttle, brake, clutch] {
        fraction(signal);
    }
    for signal in [speed_mps, engine_speed_rad_s] {
        nonnegative(signal);
    }
    keep_if(steering, |v| (-1.0..=1.0).contains(v));
    let Fuel {
        level_l,
        capacity_l,
        per_lap_l,
        laps_left,
        history,
        energy,
        energy_per_lap,
        lap_projection_l,
    } = fuel;
    for signal in [level_l, capacity_l, per_lap_l, laps_left] {
        finite(signal);
    }
    fraction(energy);
    fraction(energy_per_lap);
    keep_if(lap_projection_l, |v| v.is_finite() && *v >= 0.0);
    let PitService {
        refuel_target_l,
        refuel_added_l,
        remaining_s,
        tyres,
    } = pit_service;
    for signal in [refuel_target_l, refuel_added_l, remaining_s] {
        keep_if(signal, |v| v.is_finite() && *v >= 0.0);
    }
    keep_if(tyres, |v| *v <= 4);
    keep_if(&mut stint.elapsed_s, |v| v.is_finite() && *v >= 0.0);
    for entry in history {
        if entry.is_some_and(|(_, litres)| !litres.is_finite() || litres <= 0.0) {
            *entry = None;
        }
    }
    finite(delta_best_s);
    keep_if(pit_loss_s, |v| v.is_finite() && *v >= 0.0);
    let Damage {
        aero,
        body,
        suspension,
        tyre_wear,
        ..
    } = damage;
    fraction(aero);
    fraction(body);
    fraction(suspension);
    tyre_wear.iter_mut().for_each(fraction);
}

fn sanitize_weather(weather: &mut Weather) {
    let Weather {
        air_temperature_k,
        track_temperature_k,
        wind_speed_mps,
        wind_direction_rad,
        rain,
        track_wetness,
        pressure_pa,
    } = weather;
    for quality in [
        air_temperature_k,
        track_temperature_k,
        wind_speed_mps,
        pressure_pa,
    ] {
        keep_if(quality, |v| v.is_finite() && *v >= 0.0);
    }
    keep_if(wind_direction_rad, |v| {
        (0.0..std::f64::consts::TAU).contains(v)
    });
    fraction(rain);
    fraction(track_wetness);
}

fn fraction(quality: &mut Quality<f64>) {
    keep_if(quality, |v| (0.0..=1.0).contains(v));
}

fn finite_gap(gap: &Gap) -> bool {
    !matches!(gap, Gap::Time { seconds } if !seconds.is_finite())
}

fn finite(quality: &mut Quality<f64>) {
    keep_if(quality, |value| value.is_finite());
}

fn nonnegative(quality: &mut Quality<f64>) {
    keep_if(quality, |value| value.is_finite() && *value >= 0.0);
}

fn keep_if<T>(quality: &mut Quality<T>, ok: impl Fn(&T) -> bool) {
    let (Quality::Reliable(value) | Quality::Estimated(value) | Quality::Stale(value)) = quality
    else {
        return;
    };
    if !ok(value) {
        *quality = Quality::Unavailable;
    }
}

#[cfg(test)]
mod tests {
    use vantare_domain::{Capabilities, Capability, Player, SessionId, Source};

    use super::*;

    #[test]
    fn car_numeric_bounds_preserve_valid_quality_and_reject_invalid_values() {
        for (value, lap_ok, rating_ok) in [
            (f64::NAN, false, false),
            (f64::INFINITY, false, false),
            (f64::NEG_INFINITY, false, false),
            (-0.001, false, false),
            (0.0, false, true),
            (0.001, true, true),
            (100.0, true, true),
            (100.001, true, false),
        ] {
            for quality in [
                Quality::Reliable(value),
                Quality::Estimated(value),
                Quality::Stale(value),
            ] {
                let mut state = State {
                    cars: vec![Car {
                        estimated_lap_s: quality,
                        safety_rating: quality,
                        ..Car::default()
                    }],
                    ..State::default()
                };
                sanitize(&mut state);
                assert_eq!(
                    state.cars[0].estimated_lap_s,
                    if lap_ok {
                        quality
                    } else {
                        Quality::Unavailable
                    }
                );
                assert_eq!(
                    state.cars[0].safety_rating,
                    if rating_ok {
                        quality
                    } else {
                        Quality::Unavailable
                    }
                );
            }
        }
    }

    #[test]
    fn session_timing_rejects_nonfinite_and_negative_values_without_clamping() {
        for value in [f64::NAN, f64::INFINITY, f64::NEG_INFINITY, -0.001] {
            for quality in [
                Quality::Reliable(value),
                Quality::Estimated(value),
                Quality::Stale(value),
            ] {
                let mut state = State::default();
                let timing = &mut state.session.timing;
                timing.started_at_s = quality;
                timing.finished_at_s = quality;
                timing.scheduled_end_s = quality;
                timing.distance_to_start_line_m = quality;
                timing.next_starts_at_s = quality;
                sanitize(&mut state);
                assert_eq!(
                    state.session.timing,
                    vantare_domain::SessionTiming::default()
                );
            }
        }
    }

    #[test]
    fn player_nonnegative_bounds_reject_nonfinite_and_negative_without_clamping() {
        for (value, valid) in [
            (f64::NAN, false),
            (f64::INFINITY, false),
            (f64::NEG_INFINITY, false),
            (-0.001, false),
            (-0.0, true),
            (0.0, true),
            (0.001, true),
            (100.0, true),
        ] {
            for quality in [
                Quality::Reliable(value),
                Quality::Estimated(value),
                Quality::Stale(value),
            ] {
                let mut state = State {
                    player: Some(Player::default()),
                    ..State::default()
                };
                let player = state.player.as_mut().expect("jugador");
                player.fuel.lap_projection_l = quality;
                player.pit_loss_s = quality;
                player.stint.elapsed_s = quality;
                player.pit_service = PitService {
                    refuel_target_l: quality,
                    refuel_added_l: quality,
                    remaining_s: quality,
                    tyres: Quality::Unavailable,
                };
                sanitize(&mut state);
                let player = state.player.expect("jugador");
                let expected = if valid { quality } else { Quality::Unavailable };
                assert_eq!(player.fuel.lap_projection_l, expected);
                assert_eq!(player.pit_loss_s, expected);
                assert_eq!(player.stint.elapsed_s, expected);
                assert_eq!(player.pit_service.refuel_target_l, expected);
                assert_eq!(player.pit_service.refuel_added_l, expected);
                assert_eq!(player.pit_service.remaining_s, expected);
            }
        }
    }

    #[test]
    fn steering_and_tyre_count_keep_inclusive_endpoints_in_every_quality() {
        for (value, valid) in [
            (f64::NAN, false),
            (f64::INFINITY, false),
            (f64::NEG_INFINITY, false),
            (-1.001, false),
            (-1.0, true),
            (0.0, true),
            (1.0, true),
            (1.001, false),
        ] {
            for quality in [
                Quality::Reliable(value),
                Quality::Estimated(value),
                Quality::Stale(value),
            ] {
                let mut player = Player::default();
                player.telemetry.steering = quality;
                sanitize_player(&mut player);
                assert_eq!(
                    player.telemetry.steering,
                    if valid { quality } else { Quality::Unavailable }
                );
            }
        }
        for (value, valid) in [
            (0, true),
            (1, true),
            (4, true),
            (5, false),
            (u8::MAX, false),
        ] {
            for quality in [
                Quality::Reliable(value),
                Quality::Estimated(value),
                Quality::Stale(value),
            ] {
                let mut player = Player::default();
                player.pit_service.tyres = quality;
                sanitize_player(&mut player);
                assert_eq!(
                    player.pit_service.tyres,
                    if valid { quality } else { Quality::Unavailable }
                );
            }
        }
    }

    #[test]
    fn fuel_history_accepts_only_finite_strictly_positive_consumption() {
        for (litres, valid) in [
            (f64::NAN, false),
            (f64::INFINITY, false),
            (f64::NEG_INFINITY, false),
            (-0.001, false),
            (0.0, false),
            (-0.0, false),
            (0.001, true),
            (4.0, true),
        ] {
            let mut player = Player::default();
            player.fuel.history.fill(Some((23, litres)));
            sanitize_player(&mut player);
            let expected = if valid { Some((23, litres)) } else { None };
            assert!(player.fuel.history.iter().all(|entry| *entry == expected));
        }
        let mut player = Player::default();
        sanitize_player(&mut player);
        assert!(player.fuel.history.iter().all(Option::is_none));
    }

    #[test]
    fn pit_booleans_expire_and_invalid_estimates_cannot_escape_the_core() {
        for raw in [f64::NAN, f64::INFINITY, -1.0, 0.0] {
            let mut state = State {
                cars: vec![Car {
                    estimated_lap_s: Quality::Estimated(raw),
                    ..Car::default()
                }],
                ..State::default()
            };
            sanitize(&mut state);
            assert_eq!(state.cars[0].estimated_lap_s, Quality::Unavailable);
        }
        let mut state = State {
            cars: vec![Car {
                estimated_lap_s: Quality::Estimated(90.0),
                ..Car::default()
            }],
            player: Some(Player {
                pit_limiter_active: Quality::Reliable(false),
                pit_stop_stopped: Quality::Reliable(true),
                ..Player::default()
            }),
            ..State::default()
        };
        sanitize(&mut state);
        degrade(&mut state);
        assert_eq!(state.cars[0].estimated_lap_s, Quality::Stale(90.0));
        let p = state.player.expect("jugador");
        assert_eq!(p.pit_limiter_active, Quality::Stale(false));
        assert_eq!(p.pit_stop_stopped, Quality::Stale(true));
    }

    #[test]
    fn velocity_is_sanitized_and_both_signals_expire() {
        for velocity in [[f64::NAN, 1.0], [1.0, f64::INFINITY]] {
            for quality in [
                Quality::Reliable(velocity),
                Quality::Estimated(velocity),
                Quality::Stale(velocity),
            ] {
                let mut state = State {
                    cars: vec![Car {
                        velocity_mps: quality,
                        ..Car::default()
                    }],
                    ..State::default()
                };
                sanitize(&mut state);
                assert_eq!(state.cars[0].velocity_mps, Quality::Unavailable);
            }
        }
        let mut state = State {
            cars: vec![Car {
                velocity_mps: Quality::Reliable([-2.0, 40.0]),
                pending_penalties: Quality::Estimated(1),
                ..Car::default()
            }],
            ..State::default()
        };
        sanitize(&mut state);
        degrade(&mut state);
        assert_eq!(state.cars[0].velocity_mps, Quality::Stale([-2.0, 40.0]));
        assert_eq!(state.cars[0].pending_penalties, Quality::Stale(1));
        state.cars[0].velocity_mps = Quality::Unavailable;
        state.cars[0].pending_penalties = Quality::Unavailable;
        degrade(&mut state);
        assert_eq!(state.cars[0].velocity_mps, Quality::Unavailable);
        assert_eq!(state.cars[0].pending_penalties, Quality::Unavailable);
    }

    #[test]
    fn new_signals_are_sanitized_and_degraded_without_losing_history() {
        let mut obs = observation(vec![car(1, 1)]);
        obs.state.cars[0].relative_s = Quality::Reliable(f64::INFINITY);
        obs.state.cars[0].relative_laps = Quality::Estimated(-2);
        obs.state.player = Some(Player {
            car: CarId(1),
            telemetry: Telemetry {
                steering: Quality::Reliable(1.1),
                ..Telemetry::default()
            },
            ..Player::default()
        });
        let player = obs.state.player.as_mut().expect("jugador");
        player.fuel.history[0] = Some((1, 3.5));
        player.fuel.history[1] = Some((2, f64::NAN));
        sanitize(&mut obs.state);
        assert_eq!(obs.state.cars[0].relative_s, Quality::Unavailable);
        assert_eq!(
            obs.state.player.expect("jugador").telemetry.steering,
            Quality::Unavailable
        );
        obs.state.cars[0].relative_s = Quality::Estimated(-2.0);
        obs.state
            .player
            .as_mut()
            .expect("jugador")
            .telemetry
            .steering = Quality::Reliable(-0.5);
        let before = Snapshot {
            state: obs.state,
            ..Snapshot::default()
        };
        let after = stale(&before);
        assert_eq!(after.state.source_state, SourceState::Stale);
        assert_eq!(after.state.cars[0].relative_s, Quality::Stale(-2.0));
        assert_eq!(after.state.cars[0].relative_laps, Quality::Stale(-2));
        let player = after.state.player.expect("jugador");
        assert_eq!(player.telemetry.steering, Quality::Stale(-0.5));
        assert_eq!(player.fuel.history[0], Some((1, 3.5)));
        assert_eq!(player.fuel.history[1], None);
    }

    fn car(id: u32, position: u32) -> Car {
        Car {
            id: CarId(id),
            position: Quality::Reliable(position),
            in_pits: Quality::Reliable(false),
            ..Car::default()
        }
    }

    fn observation(cars: Vec<Car>) -> Observation {
        Observation {
            state: State {
                capabilities: Capabilities {
                    gaps: Capability::Fresh,
                    positions: Capability::Supported,
                    ..Capabilities::default()
                },
                cars,
                ..State::default()
            },
            ..Observation::default()
        }
    }

    #[test]
    fn revision_is_one_counter_per_epoch_and_origin_is_kept() {
        let mut trackers = Trackers::default();
        let mut obs = observation(vec![car(1, 1)]);
        obs.origin.source = Source {
            simulator: "test",
            ..Source::default()
        };
        let first = merge(None, obs.clone(), 7, &mut trackers).unwrap();
        assert_eq!((first.epoch, first.sequence), (7, 1));
        assert_eq!(first.origin, obs.origin);
        let second = merge(Some(&first), obs.clone(), 7, &mut trackers).unwrap();
        assert_eq!(second.sequence, 2);
        let old = stale(&second);
        assert_eq!(old.sequence, 3, "la bajada a obsoleto comparte contador");
        assert_eq!(
            merge(Some(&old), obs.clone(), 7, &mut trackers)
                .unwrap()
                .sequence,
            4
        );
        // Época nueva: la secuencia vuelve a 1.
        assert_eq!(
            merge(Some(&old), obs, 8, &mut trackers).unwrap().sequence,
            1
        );
    }

    #[test]
    fn duplicate_cars_are_rejected() {
        let obs = observation(vec![car(1, 1), car(2, 2), car(1, 3)]);
        assert_eq!(
            merge(None, obs, 1, &mut Trackers::default()),
            Err(Reject::DuplicateCar(CarId(1)))
        );
    }

    #[test]
    fn adapter_source_state_is_preserved_across_observations() {
        let mut trackers = Trackers::default();
        let mut previous = None;
        for declared in [
            SourceState::Live,
            SourceState::Waiting,
            SourceState::Stale,
            SourceState::Live,
        ] {
            let mut obs = observation(vec![car(1, 1)]);
            obs.state.source_state = declared;
            let snapshot = merge(previous.as_ref(), obs, 1, &mut trackers).unwrap();
            assert_eq!(snapshot.state.source_state, declared);
            assert_eq!(stale(&snapshot).state.source_state, SourceState::Stale);
            previous = Some(snapshot);
        }
    }

    #[test]
    fn session_change_carries_nothing_over() {
        let mut trackers = Trackers::default();
        let mut first = observation(vec![car(1, 1)]);
        first.state.session.id = SessionId(1);
        first.state.cars[0].last_lap_s = Quality::Reliable(90.0);
        let before = merge(None, first, 1, &mut trackers).unwrap();
        let mut next = observation(vec![car(1, 1)]);
        next.state.session.id = SessionId(2);
        let after = merge(Some(&before), next, 1, &mut trackers).unwrap();
        assert_eq!(after.sequence, 2, "misma época, sesión nueva");
        assert_eq!(after.state.cars[0].last_lap_s, Quality::Unavailable);
    }

    #[test]
    fn accumulated_trackers_reset_on_session_or_player_change() {
        let mut trackers = Trackers::default();
        let mut first = observation(vec![car(1, 1)]);
        first.state.session.id = SessionId(1);
        first.state.cars[0].laps = Quality::Reliable(1);
        first.state.player = Some(Player {
            car: CarId(1),
            fuel: Fuel {
                level_l: Quality::Reliable(100.0),
                ..Fuel::default()
            },
            ..Player::default()
        });
        let mut preceding = first.clone();
        preceding.state.cars[0].laps = Quality::Reliable(0);
        merge(None, preceding, 1, &mut trackers).unwrap();
        merge(None, first.clone(), 1, &mut trackers).unwrap();
        let mut second = first.clone();
        second.state.cars[0].laps = Quality::Reliable(2);
        second.state.player.as_mut().unwrap().fuel.level_l = Quality::Reliable(96.0);
        let snapshot = merge(None, second, 1, &mut trackers).unwrap();
        assert_eq!(
            snapshot.state.player.unwrap().fuel.per_lap_l,
            Quality::Estimated(4.0),
            "misma sesión: la vuelta medida se conserva"
        );

        let mut other_session = first.clone();
        other_session.state.session.id = SessionId(2);
        let snapshot = merge(None, other_session, 1, &mut trackers).unwrap();
        assert_eq!(
            snapshot.state.player.unwrap().fuel.per_lap_l,
            Quality::Unavailable,
            "sesión nueva: la memoria se descarta"
        );

        let mut other_car = first;
        other_car.state.player.as_mut().unwrap().car = CarId(2);
        other_car.state.cars.push(car(2, 2));
        let snapshot = merge(None, other_car, 1, &mut trackers).unwrap();
        assert_eq!(
            snapshot.state.player.unwrap().fuel.per_lap_l,
            Quality::Unavailable,
            "coche de jugador nuevo: la memoria se descarta"
        );
    }

    #[test]
    fn tracker_scope_retains_metadata_history_but_resets_on_source_change() {
        type Change = fn(&mut Observation);
        let cases: [(&str, Change, bool); 4] = [
            (
                "track",
                |o| {
                    o.state.session.track_name = Quality::Stale("same".into());
                },
                true,
            ),
            (
                "kind",
                |o| {
                    o.state.session.kind = Quality::Stale(vantare_domain::SessionKind::Race);
                },
                true,
            ),
            ("source", |o| o.origin.source.simulator = "other", false),
            (
                "situation",
                |o| {
                    o.state.driving_situation = vantare_domain::DrivingSituation::Garage;
                },
                true,
            ),
        ];
        for (label, change, retained) in cases {
            let mut trackers = Trackers::default();
            let mut next = observation(vec![car(1, 1)]);
            next.state.session.track_name = Quality::Reliable("same".into());
            next.state.session.kind = Quality::Reliable(vantare_domain::SessionKind::Race);
            next.state.player = Some(Player {
                car: CarId(1),
                fuel: Fuel {
                    level_l: Quality::Reliable(100.0),
                    ..Fuel::default()
                },
                ..Player::default()
            });
            for lap in 0..=2 {
                next.state.cars[0].laps = Quality::Reliable(lap);
                if lap == 2 {
                    next.state.player.as_mut().unwrap().fuel.level_l = Quality::Reliable(96.0);
                }
                merge(None, next.clone(), 1, &mut trackers).unwrap();
            }
            change(&mut next);
            let result = merge(None, next, 1, &mut trackers).unwrap();
            assert_eq!(
                result.state.player.unwrap().fuel.per_lap_l,
                if retained {
                    Quality::Estimated(4.0)
                } else {
                    Quality::Unavailable
                },
                "{label}"
            );
        }
    }

    #[test]
    fn weather_and_damage_defaults_are_unavailable() {
        let mut obs = observation(vec![car(1, 1)]);
        obs.state.player = Some(Player::default());
        let snapshot = merge(None, obs, 1, &mut Trackers::default()).unwrap();
        assert_eq!(snapshot.state.session.weather, Weather::default());
        assert_eq!(snapshot.state.player.unwrap().damage, Damage::default());
        assert_eq!(snapshot.state.capabilities.weather, Capability::Unsupported);
        assert_eq!(snapshot.state.capabilities.damage, Capability::Unsupported);
    }

    fn weather_with(value: Quality<f64>) -> Weather {
        Weather {
            air_temperature_k: value,
            track_temperature_k: value,
            wind_speed_mps: value,
            wind_direction_rad: value,
            rain: value,
            track_wetness: value,
            pressure_pa: value,
        }
    }

    fn damage_with(value: Quality<f64>) -> Damage {
        Damage {
            aero: value,
            body: value,
            suspension: value,
            tyre_wear: [value; 4],
            ..Damage::default()
        }
    }

    #[test]
    fn weather_and_damage_degrade_all_fields_without_losing_values() {
        for quality in [
            Quality::Reliable(0.5),
            Quality::Estimated(0.5),
            Quality::Stale(0.5),
            Quality::Unavailable,
        ] {
            let mut obs = observation(vec![car(1, 1)]);
            obs.state.capabilities.weather = Capability::Fresh;
            obs.state.capabilities.damage = Capability::Fresh;
            obs.state.session.weather = weather_with(quality);
            obs.state.player = Some(Player {
                damage: damage_with(quality),
                ..Player::default()
            });
            let fresh = merge(None, obs, 1, &mut Trackers::default()).unwrap();
            let old = stale(&fresh);
            let expected = match quality {
                Quality::Unavailable => Quality::Unavailable,
                _ => Quality::Stale(0.5),
            };
            assert_eq!(old.state.session.weather, weather_with(expected));
            assert_eq!(old.state.player.unwrap().damage, damage_with(expected));
            assert_eq!(old.state.capabilities.weather, Capability::WithData);
            assert_eq!(old.state.capabilities.damage, Capability::WithData);
            assert_eq!(fresh.state.session.weather, weather_with(quality));
            assert_eq!(fresh.state.player.unwrap().damage, damage_with(quality));
        }
    }

    #[test]
    fn invalid_weather_and_damage_are_absent_in_every_quality() {
        for value in [f64::NAN, f64::INFINITY, f64::NEG_INFINITY, -1.0] {
            for quality in [
                Quality::Reliable(value),
                Quality::Estimated(value),
                Quality::Stale(value),
            ] {
                let mut obs = observation(vec![car(1, 1)]);
                obs.state.session.weather = weather_with(quality);
                obs.state.player = Some(Player {
                    damage: damage_with(quality),
                    ..Player::default()
                });
                let snapshot = merge(None, obs, 1, &mut Trackers::default()).unwrap();
                assert_eq!(snapshot.state.session.weather, Weather::default());
                assert_eq!(snapshot.state.player.unwrap().damage, Damage::default());
            }
        }
    }

    #[test]
    fn weather_and_damage_bounds_reject_without_clamping() {
        for value in [0.0, 1.0, 1.01] {
            let quality = Quality::Reliable(value);
            let mut obs = observation(vec![car(1, 1)]);
            obs.state.session.weather = weather_with(quality);
            obs.state.player = Some(Player {
                damage: damage_with(quality),
                ..Player::default()
            });
            let snapshot = merge(None, obs, 1, &mut Trackers::default()).unwrap();
            let expected = if value <= 1.0 {
                quality
            } else {
                Quality::Unavailable
            };
            let weather = snapshot.state.session.weather;
            assert_eq!(weather.rain, expected);
            assert_eq!(weather.track_wetness, expected);
            assert_eq!(weather.air_temperature_k, quality);
            assert_eq!(weather.track_temperature_k, quality);
            assert_eq!(weather.wind_speed_mps, quality);
            assert_eq!(weather.wind_direction_rad, quality);
            assert_eq!(weather.pressure_pa, quality);
            assert_eq!(snapshot.state.player.unwrap().damage, damage_with(expected));
        }
        for value in [std::f64::consts::TAU, 7.0] {
            let mut weather = weather_with(Quality::Reliable(0.5));
            weather.wind_direction_rad = Quality::Reliable(value);
            sanitize_weather(&mut weather);
            assert_eq!(weather.wind_direction_rad, Quality::Unavailable);
            assert_eq!(weather.rain, Quality::Reliable(0.5));
        }
    }

    #[test]
    fn non_finite_numbers_become_unavailable() {
        let mut trackers = Trackers::default();
        let mut obs = observation(vec![car(1, 1), car(2, 2)]);
        obs.state.cars[0].last_lap_s = Quality::Reliable(f64::NAN);
        obs.state.cars[0].best_lap_s = Quality::Reliable(91.0);
        obs.state.cars[1].gap_leader = Quality::Reliable(Gap::Time {
            seconds: f64::INFINITY,
        });
        obs.state.cars[1].pose = Quality::Stale(Pose {
            x_m: 0.0,
            y_m: f64::NAN,
            yaw_rad: 0.0,
        });
        obs.state.player = Some(Player {
            car: CarId(1),
            telemetry: Telemetry {
                throttle: Quality::Reliable(f64::NEG_INFINITY),
                brake: Quality::Reliable(0.5),
                ..Telemetry::default()
            },
            ..Player::default()
        });
        let snapshot = merge(None, obs, 1, &mut trackers).unwrap();
        let cars = &snapshot.state.cars;
        assert_eq!(cars[0].last_lap_s, Quality::Unavailable);
        assert_eq!(cars[0].best_lap_s, Quality::Reliable(91.0));
        // El gap infinito no se usa para derivar nada.
        assert_eq!(cars[1].gap_leader, Quality::Unavailable);
        assert_eq!(cars[1].pose, Quality::Unavailable);
        let telemetry = snapshot.state.player.unwrap().telemetry;
        assert_eq!(telemetry.throttle, Quality::Unavailable);
        assert_eq!(telemetry.brake, Quality::Reliable(0.5));
    }

    #[test]
    fn merge_derives_before_publishing() {
        let mut trackers = Trackers::default();
        let mut obs = observation(vec![car(1, 1), car(2, 2)]);
        obs.state.cars[1].gap_leader = Quality::Reliable(Gap::Time { seconds: 4.0 });
        let snapshot = merge(None, obs, 1, &mut trackers).unwrap();
        assert_eq!(
            snapshot.state.cars[1].gap_ahead,
            Quality::Estimated(Gap::Time { seconds: 4.0 })
        );
    }

    #[test]
    fn stale_downgrades_current_data_and_capabilities_only() {
        let mut trackers = Trackers::default();
        let mut obs = observation(vec![car(1, 1)]);
        obs.state.cars[0].best_lap_s = Quality::Estimated(90.0);
        obs.state.cars[0].last_sectors_s = vec![Quality::Reliable(30.0), Quality::Unavailable];
        obs.state.flags = Quality::Reliable(Vec::new());
        obs.state.player = Some(Player {
            car: CarId(1),
            telemetry: Telemetry {
                throttle: Quality::Reliable(1.0),
                ..Telemetry::default()
            },
            ..Player::default()
        });
        let fresh = merge(None, obs, 1, &mut trackers).unwrap();
        let old = stale(&fresh);
        let state = &old.state;
        assert_eq!(state.capabilities.gaps, Capability::WithData);
        assert_eq!(state.capabilities.positions, Capability::Supported);
        assert_eq!(state.cars[0].position, Quality::Stale(1));
        assert_eq!(state.cars[0].best_lap_s, Quality::Stale(90.0));
        assert_eq!(
            state.cars[0].last_sectors_s,
            [Quality::Stale(30.0), Quality::Unavailable]
        );
        assert_eq!(state.flags, Quality::Stale(Vec::new()));
        assert_eq!(
            state.player.as_ref().unwrap().telemetry.throttle,
            Quality::Stale(1.0)
        );
        assert_eq!(state.cars[0].last_lap_s, Quality::Unavailable);
        assert_eq!(fresh.state.cars[0].position, Quality::Reliable(1));
    }
}
