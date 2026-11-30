//! #2934: the host's exit code per close, with the UI as a real child on the real
//! pipe and the production loop. The supervisor keeps core, overlays and recording
//! only on 11. Built on the characterisation of #2916.
//! #2935: the X is decided at confirmation by the photos a fake core publishes to
//! the host's own source watch.
use super::*;
use crate::protocol::Request;
use vantare_domain::{Snapshot, SourceKind, SourceState};
use vantare_ipc::{Demand, Publisher};

/// UI side: after the close request it accepts (`close-allow`), vetoes
/// (`close-veto`), stays silent (`close-silent`), accepts and leaves at once
/// (`close-leave`) or dies without answering (`close-crash`). `close-gone` reads
/// nothing: it leaves as soon as the test releases it.
pub(super) fn peer(pipe: &mut Pipe, mode: &str) {
    if mode == "close-gone" {
        return;
    }
    let mut reader = frame::Reader::default();
    while !matches!(
        reader.next::<HostToUi>(pipe).expect("host frame"),
        Some(HostToUi::CloseRequested { .. })
    ) {}
    if mode == "close-crash" {
        std::process::exit(3);
    }
    if mode != "close-silent" {
        let allow = mode != "close-veto";
        frame::write(pipe, &UiToHost::CloseAnswer { allow }).expect("close answer");
    }
    if mode == "close-leave" {
        std::process::exit(0);
    }
}

/// Bounded wait for something that crosses the real pipe; the deadline only
/// turns a hang into a failure.
fn until(what: &str, mut done: impl FnMut() -> bool) {
    let deadline = Instant::now() + Duration::from_secs(10);
    while !done() {
        assert!(Instant::now() < deadline, "{what}");
        std::thread::yield_now();
    }
}

struct FakeCore {
    publisher: Publisher,
    sequence: u64,
}

struct Ui {
    source: Option<FakeCore>,
    args: Args,
    session: Session,
    child: UiChild,
    pipe: Pipe,
    reader: frame::Reader,
    done: Signal,
    _listener: Listener,
    _root: Root,
}
impl Ui {
    fn admitted(mode: &str) -> Self {
        let root = Root::new();
        let done = Signal::new().expect("peer stop");
        let (name, stop, listener, pipe) = endpoint();
        let mut child = spawn_peer(mode, &name, &"a".repeat(64), &done);
        let args = args(&root.path);
        let (pipe, reader) = accept_ui(
            &args,
            &mut child,
            &std::env::current_exe().expect("image"),
            pipe,
            &stop,
            &"a".repeat(64),
            || false,
        )
        .expect("admission")
        .expect("connected");
        let session = restart_session(&root.path, &name);
        Self {
            source: None,
            args,
            session,
            child,
            pipe,
            reader,
            done,
            _listener: listener,
            _root: root,
        }
    }
    /// Publishes a photo from a fake core and waits until the host's watch has
    /// taken it in. Every call must change "connected", so the wait proves it.
    fn publish(&mut self, kind: SourceKind, state: SourceState, connected: bool) {
        let session = &mut self.session;
        let core = self.source.get_or_insert_with(|| {
            let name = format!(
                "vantare-hub-test-source-{}",
                vantare_services::random_id().expect("endpoint id")
            );
            let publisher = Publisher::new(&name, |_| true).expect("fake core");
            session.core.watch_source(&name);
            let demand = publisher.demand_source();
            until("the host subscribes", || {
                demand.current().contains(vantare_ipc::Signal::SessionInfo)
            });
            FakeCore {
                publisher,
                sequence: 0,
            }
        });
        assert_ne!(session.core.source_connected(), connected);
        core.sequence += 1;
        let mut snapshot = Snapshot {
            epoch: 1,
            sequence: core.sequence,
            ..Snapshot::default()
        };
        snapshot.origin.source.simulator = "lmu";
        snapshot.origin.source.kind = kind;
        snapshot.state.source_state = state;
        core.publisher
            .publish(Arc::new(snapshot))
            .expect("fake photo");
        until(&format!("{kind:?} {state:?} reaches the host"), || {
            session.core.source_connected() == connected
        });
    }
    /// The X travels as the UI's own `window.close` request; the rest start in the host.
    fn close(&mut self, reason: CloseReason, now: Instant) -> io::Result<()> {
        if reason == CloseReason::Window {
            let request = UiToHost::Request {
                id: 0,
                request: Request::WindowClose {},
            };
            assert!(self.session.receive(&mut self.pipe, &request)?);
            return Ok(());
        }
        self.session.request_close_at(&mut self.pipe, reason, now)
    }
    fn serve(&mut self) -> io::Result<u8> {
        serve_ui(
            &self.args,
            &mut self.session,
            &mut self.child,
            &mut self.pipe,
            &mut self.reader,
            || false,
        )
    }
    fn answer(&mut self) -> UiToHost {
        loop {
            if let Some(value) = self
                .reader
                .next::<UiToHost>(&mut self.pipe)
                .expect("UI answer")
            {
                return value;
            }
        }
    }
    fn left(&mut self) -> bool {
        self.child.0.wait().expect("peer exit").success()
    }
}

#[test]
fn an_accepted_close_exits_with_the_code_of_its_reason_and_source() {
    for (reason, connected, expected) in [
        (CloseReason::Live, true, 11),
        (CloseReason::Live, false, 11),
        (CloseReason::Window, true, 11),
        (CloseReason::Window, false, 0),
        (CloseReason::Restart, false, 10),
        (CloseReason::Restart, true, 10),
        (CloseReason::ControlEof, true, 0),
        (CloseReason::ControlEof, false, 0),
    ] {
        let mut ui = Ui::admitted("close-allow");
        if connected {
            ui.publish(SourceKind::Live, SourceState::Live, true);
        }
        ui.close(reason, Instant::now()).expect("close request");
        assert_eq!(
            ui.serve().expect("host end"),
            expected,
            "{reason:?} {connected}"
        );
        ui.done.set();
        assert!(ui.left());
    }
}

#[test]
fn a_live_close_without_answer_exits_eleven_after_two_seconds() {
    let mut ui = Ui::admitted("close-silent");
    let asked = Instant::now()
        .checked_sub(Duration::from_millis(2001))
        .expect("host older than the close deadline");
    ui.close(CloseReason::Live, asked).expect("close request");
    assert_eq!(ui.serve().expect("host end"), 11);
    ui.done.set();
}

/// The UI is already gone when the loop looks at it, so its answer is never read.
/// The X is then decided by the source as the host ends; a race stays fixed.
#[test]
fn a_ui_gone_before_its_answer_is_read_still_gets_the_code_of_the_close() {
    use CloseReason::{Live, Window};
    for (mode, reason, pressed, ended, expected) in [
        ("close-leave", Live, false, false, Some(11)),
        ("close-crash", Live, false, false, Some(11)),
        ("close-leave", Window, true, true, Some(11)),
        ("close-crash", Window, true, true, Some(11)),
        ("close-leave", Window, false, false, Some(0)),
        ("close-crash", Window, false, false, None),
        ("close-leave", Window, false, true, Some(11)),
        ("close-leave", Window, true, false, Some(0)),
        ("close-crash", Window, true, false, None),
    ] {
        let mut ui = Ui::admitted(mode);
        if pressed {
            ui.publish(SourceKind::Live, SourceState::Paused, true);
        }
        ui.close(reason, Instant::now()).expect("close request");
        assert_eq!(ui.left(), mode == "close-leave");
        if pressed != ended {
            let state = if ended {
                SourceState::Stale
            } else {
                SourceState::Waiting
            };
            ui.publish(SourceKind::Live, state, ended);
        }
        let case = format!("{mode} {reason:?} {pressed} -> {ended}");
        match (ui.serve(), expected) {
            (Ok(code), Some(expected)) => assert_eq!(code, expected, "{case}"),
            (Err(error), None) => assert_eq!(error.kind(), io::ErrorKind::BrokenPipe),
            (result, _) => panic!("{case}: {result:?}"),
        }
    }
}

#[test]
fn a_race_that_starts_with_the_pipe_already_broken_still_exits_eleven() {
    let mut ui = Ui::admitted("close-gone");
    // Released only now: a UI that leaves during admission is refused instead.
    ui.done.set();
    assert!(ui.left());
    let failed = ui
        .close(CloseReason::Live, Instant::now())
        .expect_err("nobody reads the pipe");
    let code = session_effects::conclude(ui.session.exit_code, Err(failed));
    assert_eq!(code.expect("detach survives the broken pipe"), 11);
}

#[test]
fn a_vetoed_x_forgets_its_exit_code() {
    let mut ui = Ui::admitted("close-veto");
    ui.publish(SourceKind::Live, SourceState::Paused, true);
    ui.close(CloseReason::Window, Instant::now())
        .expect("close request");
    let answer = ui.answer();
    assert!(
        ui.session
            .receive(&mut ui.pipe, &answer)
            .expect("close protocol")
    );
    assert!(ui.session.closing.is_none());
    assert_eq!(ui.session.exit_code, 0);
    // Leaving later, with no close pending, never detaches a connected session.
    ui.done.set();
    assert!(ui.left());
    assert_eq!(ui.serve().expect("host end"), 0);
}

#[test]
fn the_x_detaches_while_the_source_is_connected() {
    use SourceKind::{Live, Replay};
    for (kind, state, expected) in [
        (Live, SourceState::Live, 11),
        (Live, SourceState::Paused, 11),
        (Live, SourceState::Stale, 11),
        (Live, SourceState::Waiting, 0),
        (Live, SourceState::Lost, 0),
        (Replay, SourceState::Live, 0),
        (Replay, SourceState::Stale, 0),
    ] {
        let mut ui = Ui::admitted("close-allow");
        if expected == 0 {
            ui.publish(Live, SourceState::Paused, true);
        }
        ui.publish(kind, state, expected == 11);
        ui.close(CloseReason::Window, Instant::now())
            .expect("close request");
        assert_eq!(
            ui.serve().expect("host end"),
            expected,
            "{kind:?} {state:?}"
        );
        ui.done.set();
        assert!(ui.left());
    }
}

/// The dialog stays open between the X and its answer: the source at that second
/// moment decides (#2935). The rights link is down, so no race close can step in.
#[test]
fn the_x_is_decided_when_it_is_confirmed_not_when_it_is_pressed() {
    use SourceState::{Live, Paused, Waiting};
    for (pressed, confirmed, expected) in [
        // The race ends with the dialog open.
        (Some(Live), Waiting, 0),
        // A race starts with the dialog open.
        (None, Live, 11),
        // The game opens already paused.
        (None, Paused, 11),
    ] {
        let mut ui = Ui::admitted("close-allow");
        if let Some(state) = pressed {
            ui.publish(SourceKind::Live, state, true);
        }
        ui.close(CloseReason::Window, Instant::now())
            .expect("close request");
        ui.publish(SourceKind::Live, confirmed, expected == 11);
        assert_eq!(
            ui.serve().expect("host end"),
            expected,
            "{pressed:?} -> {confirmed:?}"
        );
        assert_ne!(ui.session.current.rights, protocol::LinkState::Connected);
        ui.done.set();
        assert!(ui.left());
    }
}

/// The watch asks for one signal, apart from Home's demand, and gives its place in
/// the core back when the host's session ends.
#[test]
fn the_source_watch_is_cancelled_with_the_session() {
    let mut ui = Ui::admitted("close-allow");
    ui.publish(SourceKind::Live, SourceState::Paused, true);
    let core = ui.source.take().expect("fake core");
    let demand = core.publisher.demand_source();
    let mut only_session = Demand::default();
    only_session.request(vantare_ipc::Signal::SessionInfo, 0);
    assert_eq!(demand.current(), only_session);
    drop(ui.session);
    // The publisher notices on its next heartbeat.
    until("the core place is free again", || {
        demand.current().is_empty()
    });
    ui.done.set();
}
