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

/// What was last heard from the core. A pipe silent for its own I/O timeout while
/// the host watches means a lost source until a new photo says otherwise: the next
/// heartbeat may come from a restarted core with no game, which sends none (#2940).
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
        if activity != self.activity {
            self.activity = activity;
            self.silence = Duration::ZERO;
        } else if since_last_look < UNWATCHED {
            // Known limit (#2946): if the core's reader thread stalls for 5 s while
            // the rest of the Hub keeps asking, this counts as a lost source until
            // a new photo arrives; it is nearly impossible, so it gets no more code.
            self.silence = self.silence.saturating_add(since_last_look);
            if self.silence >= IO_TIMEOUT {
                self.connected = false;
            }
        }
        if let Some(photo) = photo {
            self.connected = connected(photo);
            self.silence = Duration::ZERO;
        }
        self.connected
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
    /// Messages received, heartbeats included.
    #[cfg(test)]
    pub(super) fn activity(&self) -> u64 {
        self.photos.activity()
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
    fn a_watched_silence_loses_the_source_until_the_next_photo() {
        let paused = photo(SourceKind::Live, SourceState::Paused);
        let mut now = Instant::now();
        let mut heard = Heard::default();
        assert!(!heard.observe(0, None, now), "nothing heard yet");
        assert!(heard.observe(2, Some(&paused), now));
        // A heartbeat inside the limit renews it.
        for activity in 3..6 {
            assert!(quiet(&mut heard, activity - 1, &mut now, 4));
            assert!(heard.observe(activity, None, now));
        }
        assert!(quiet(&mut heard, 5, &mut now, 4));
        let almost = now + Duration::from_millis(999);
        assert!(heard.observe(5, None, almost));
        now = almost + Duration::from_millis(1);
        assert!(!heard.observe(5, None, now), "the I/O timeout is up");
        // Whoever greets or beats now may know nothing of that photo.
        assert!(!heard.observe(6, None, now));
        assert!(!quiet(&mut heard, 6, &mut now, 1));
        assert!(heard.observe(7, Some(&paused), now));
    }

    #[test]
    fn time_the_host_was_not_looking_is_not_silence() {
        let paused = photo(SourceKind::Live, SourceState::Paused);
        let asleep = Duration::from_secs(3600);
        let mut now = Instant::now();
        let mut heard = Heard::default();
        assert!(heard.observe(2, Some(&paused), now));
        assert!(quiet(&mut heard, 2, &mut now, 3));
        // The PC wakes up: the jump neither counts nor forgets the 3 s already watched.
        now += asleep;
        assert!(heard.observe(2, None, now));
        assert!(quiet(&mut heard, 2, &mut now, 1));
        assert!(!quiet(&mut heard, 2, &mut now, 1), "nothing really arrived");
        // Nor does another jump bring a lost source back.
        now += asleep;
        assert!(!heard.observe(2, None, now));
    }
}
