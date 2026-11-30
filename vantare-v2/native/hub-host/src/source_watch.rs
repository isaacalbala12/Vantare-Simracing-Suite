//! Whether the session's source is connected. Closing the Hub then drops only the
//! Hub: core, overlays and recording go on (#2935). Same rule as the frozen GPUI
//! Hub (`hub/src/lifecycle.rs`).
use std::time::{Duration, Instant};
use vantare_domain::{Snapshot, SourceKind, SourceState};
use vantare_ipc::{Demand, Peer, Signal, Subscriber, transport::IO_TIMEOUT};

/// A paused or stalled live source still owns its overlays.
fn connected(snapshot: &Snapshot) -> bool {
    snapshot.origin.source.kind == SourceKind::Live
        && !matches!(
            snapshot.state.source_state,
            SourceState::Waiting | SourceState::Lost
        )
}

/// Longer than this between two looks and the host was not watching, as after a
/// suspended PC: that time is not silence. The core beats every second and the
/// host looks several times in between.
const UNWATCHED: Duration = Duration::from_secs(2);

/// What was last heard from the core. The source reads as lost only while the pipe
/// stays silent for its own I/O timeout: a heartbeat or a photo brings back what
/// the last photo said (#2940).
#[derive(Default)]
struct Heard {
    connected: bool,
    activity: u64,
    /// Watched time with nothing arriving.
    silence: Duration,
    looked: Option<Instant>,
}
impl Heard {
    fn observe(&mut self, activity: u64, photo: Option<&Snapshot>, now: Instant) -> bool {
        let since_last_look = self.looked.replace(now).map_or(Duration::ZERO, |looked| {
            now.saturating_duration_since(looked)
        });
        if let Some(photo) = photo {
            self.connected = connected(photo);
        }
        if photo.is_some() || activity != self.activity {
            self.activity = activity;
            self.silence = Duration::ZERO;
        } else if since_last_look < UNWATCHED {
            self.silence = self.silence.saturating_add(since_last_look);
        }
        self.connected && self.silence < IO_TIMEOUT
    }
}

/// A subscription of its own, apart from the one Home turns on and off. It takes
/// one of the core's eight places until it is dropped.
pub(super) struct SourceWatch {
    photos: Subscriber,
    heard: Heard,
}
impl SourceWatch {
    pub(super) fn start(
        pipe: &str,
        accept_peer: impl Fn(&Peer) -> bool + Send + Sync + 'static,
    ) -> Result<Self, vantare_ipc::Error> {
        // The cadence only limits steady photos: a change of state arrives at once.
        let mut demand = Demand::default();
        demand.request(Signal::SessionInfo, 1000);
        Ok(Self {
            photos: Subscriber::connect_requested(pipe, demand, accept_peer)?,
            heard: Heard::default(),
        })
    }
    pub(super) fn connected(&mut self, now: Instant) -> bool {
        let photo = self.photos.next_photo(Duration::ZERO);
        self.heard.observe(
            self.photos.activity(),
            photo.as_ref().map(|photo| &*photo.snapshot),
            now,
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn photo(kind: SourceKind, state: SourceState) -> Snapshot {
        let mut snapshot = Snapshot::default();
        snapshot.origin.source.kind = kind;
        snapshot.state.source_state = state;
        snapshot
    }

    #[test]
    fn a_live_source_stays_connected_while_paused_or_stalled() {
        for (state, expected) in [
            (SourceState::Waiting, false),
            (SourceState::Live, true),
            (SourceState::Paused, true),
            (SourceState::Stale, true),
            (SourceState::Lost, false),
        ] {
            assert_eq!(
                connected(&photo(SourceKind::Live, state)),
                expected,
                "{state:?}"
            );
            assert!(
                !connected(&photo(SourceKind::Replay, state)),
                "a replay owns no session: {state:?}"
            );
        }
    }

    /// A host that looks once a second and finds nothing new; its last answer.
    fn quiet(heard: &mut Heard, activity: u64, now: &mut Instant, seconds: u32) -> bool {
        let mut answer = false;
        for _ in 0..seconds {
            *now += Duration::from_secs(1);
            answer = heard.observe(activity, None, *now);
        }
        answer
    }

    #[test]
    fn a_silent_core_loses_the_source_only_while_the_silence_lasts() {
        let paused = photo(SourceKind::Live, SourceState::Paused);
        let mut now = Instant::now();
        let mut heard = Heard::default();
        assert!(!heard.observe(0, None, now), "nothing heard yet");
        assert!(heard.observe(2, Some(&paused), now));
        assert!(quiet(&mut heard, 2, &mut now, 4));
        let almost = now + Duration::from_millis(999);
        assert!(heard.observe(2, None, almost));
        now = almost + Duration::from_millis(1);
        assert!(!heard.observe(2, None, now), "the I/O timeout is up");
        // A heartbeat alone brings back what the last photo said and renews the limit.
        assert!(heard.observe(3, None, now));
        assert!(quiet(&mut heard, 3, &mut now, 4));
        assert!(!quiet(&mut heard, 3, &mut now, 1));
        // It does not invent a source the last photo had already given up.
        let lost = photo(SourceKind::Live, SourceState::Lost);
        assert!(!heard.observe(4, Some(&lost), now));
        assert!(!quiet(&mut heard, 4, &mut now, 5));
        assert!(!heard.observe(5, None, now));
    }

    #[test]
    fn time_the_host_was_not_looking_is_not_silence() {
        let paused = photo(SourceKind::Live, SourceState::Paused);
        let asleep = Duration::from_secs(3600);
        let mut now = Instant::now();
        let mut heard = Heard::default();
        assert!(heard.observe(2, Some(&paused), now));
        // The PC wakes up: the jump alone loses nothing.
        now += asleep;
        assert!(heard.observe(2, None, now));
        // Nothing really arrives afterwards.
        assert!(quiet(&mut heard, 2, &mut now, 4));
        assert!(!quiet(&mut heard, 2, &mut now, 1));
        // Another jump does not forget the silence already watched.
        now += asleep;
        assert!(!heard.observe(2, None, now));
        assert!(heard.observe(3, None, now));
    }
}
