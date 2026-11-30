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

/// What was last heard from the core. A pipe silent for its own I/O timeout means
/// a lost source until a new photo says otherwise.
#[derive(Default)]
struct Heard {
    connected: bool,
    activity: u64,
    at: Option<Instant>,
}
impl Heard {
    fn observe(&mut self, activity: u64, photo: Option<&Snapshot>, now: Instant) -> bool {
        if activity != self.activity {
            self.activity = activity;
            self.at = Some(now);
        } else if self
            .at
            .is_some_and(|at| now.saturating_duration_since(at) >= IO_TIMEOUT)
        {
            self.connected = false;
        }
        if let Some(photo) = photo {
            self.connected = connected(photo);
            self.at = Some(now);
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

    #[test]
    fn a_silent_core_loses_the_source_until_it_sends_a_photo_again() {
        let paused = photo(SourceKind::Live, SourceState::Paused);
        let start = Instant::now();
        let almost = IO_TIMEOUT.saturating_sub(Duration::from_millis(1));
        let mut heard = Heard::default();
        assert!(!heard.observe(0, None, start), "nothing heard yet");
        assert!(heard.observe(2, Some(&paused), start));
        assert!(heard.observe(2, None, start + almost));
        // A heartbeat alone keeps what the last photo said and renews the limit.
        let beat = start + almost;
        assert!(heard.observe(3, None, beat));
        assert!(heard.observe(3, None, beat + almost));
        assert!(!heard.observe(3, None, beat + IO_TIMEOUT));
        assert!(
            !heard.observe(4, None, beat + IO_TIMEOUT),
            "a heartbeat cannot bring back a lost source"
        );
        assert!(heard.observe(5, Some(&paused), beat + IO_TIMEOUT));
    }
}
