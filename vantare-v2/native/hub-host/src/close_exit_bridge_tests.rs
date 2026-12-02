//! #2934: the host's exit code per close, with the UI as a real child on the real
//! pipe and the production loop. The supervisor keeps core, overlays and recording
//! only on 11. Built on the characterisation of #2916.
//! #2935: the X is decided at confirmation by the photos a fake core publishes to
//! the host's own source watch.
//! #2940: a stopping session gets a plain exit, and a silent core's source comes
//! back only with a new photo.
use super::*;
use crate::protocol::Request;
use std::{
    cell::Cell,
    sync::atomic::{AtomicBool, Ordering},
    thread::JoinHandle,
};
use vantare_domain::{Snapshot, SourceKind, SourceState};
use vantare_ipc::{Demand, Publisher, control, transport::IO_TIMEOUT};

/// UI side: after the close request it accepts (`close-allow`), vetoes
/// (`close-veto`), stays silent (`close-silent`), accepts and leaves at once
/// (`close-leave`) or dies without answering (`close-crash`). `close-hangup` takes
/// any frame as the order to close its end of the pipe.
pub(super) fn peer(pipe: &mut Pipe, mode: &str) {
    let mut reader = frame::Reader::default();
    if mode == "close-hangup" {
        while reader
            .next::<HostToUi>(pipe)
            .expect("hang up order")
            .is_none()
        {}
        return;
    }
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

/// An instant whose two-second close deadline is already over.
fn overdue() -> Instant {
    Instant::now()
        .checked_sub(Duration::from_millis(2001))
        .expect("host older than the close deadline")
}

struct FakeCore {
    name: String,
    publisher: Publisher,
    sequence: u64,
}

/// A fake core's rights on the real pipe: connected, and live once the test says so.
struct FakeRights {
    live: Arc<AtomicBool>,
    stop: Arc<Stop>,
    server: Option<JoinHandle<()>>,
}
impl FakeRights {
    fn serve(photo: &str) -> Self {
        let live = Arc::new(AtomicBool::new(false));
        let stop = Arc::new(Stop::new().expect("rights stop"));
        let mut listener = Listener::new(&control::pipe_name(photo), Arc::clone(&stop), IO_TIMEOUT)
            .expect("rights listener");
        let mut next = listener.instance().expect("rights pipe");
        let observed = Arc::clone(&live);
        // One request per connection; cancelling the accept ends the thread.
        let server = std::thread::spawn(move || {
            while next.accept().is_ok() {
                let fresh = listener.instance().expect("next rights pipe");
                let mut pipe = std::mem::replace(&mut next, fresh);
                let Ok(request) = control::read::<control::Request>(&mut pipe) else {
                    continue;
                };
                let _delivered = control::write(
                    &mut pipe,
                    &control::Response {
                        version: control::VERSION,
                        sequence: request.sequence,
                        policy: control::Policy {
                            epoch: 1,
                            revision: 1,
                            checked_at_ms: control::wall_ms().expect("clock"),
                            live: observed.load(Ordering::Acquire),
                            ..control::Policy::denied(control::AccessState::Unconfigured)
                        },
                        error: None,
                    },
                );
            }
        });
        Self {
            live,
            stop,
            server: Some(server),
        }
    }
}
impl Drop for FakeRights {
    fn drop(&mut self) {
        self.stop.set();
        if let Some(server) = self.server.take() {
            let _joined = server.join();
        }
    }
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
                name,
                publisher,
                sequence: 0,
            }
        });
        assert_ne!(session.core.source_connected(Instant::now()), connected);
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
            session.core.source_connected(Instant::now()) == connected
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
        self.serve_with(|| false)
    }
    /// The production loop with the supervisor's control stdin as the test says.
    fn serve_with(&mut self, control_closed: impl Fn() -> bool) -> io::Result<u8> {
        serve_ui(
            &self.args,
            &mut self.session,
            &mut self.child,
            &mut self.pipe,
            &mut self.reader,
            control_closed,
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
    ui.close(CloseReason::Live, overdue())
        .expect("close request");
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

/// A UI that crashes while the supervisor is stopping the session leaves no error
/// in the log: the loop exits with a plain 0. Without the supervisor letting go of
/// the control stdin (or without being controlled) the failure stays (#2946).
#[test]
fn a_crashed_ui_is_a_plain_exit_only_when_the_supervisor_has_let_go() {
    for (controlled, released, expected) in [
        (true, true, Some(0)),
        (true, false, None),
        (false, true, None),
    ] {
        let mut ui = Ui::admitted("close-crash");
        ui.args.controlled = controlled;
        ui.close(CloseReason::Window, Instant::now())
            .expect("close request");
        assert!(!ui.left());
        let case = format!("{controlled} {released}");
        match (ui.serve_with(|| released), expected) {
            (Ok(code), Some(expected)) => assert_eq!(code, expected, "{case}"),
            (Err(error), None) => assert_eq!(error.kind(), io::ErrorKind::BrokenPipe, "{case}"),
            (result, _) => panic!("{case}: {result:?}"),
        }
    }
}

/// The loop itself sees the race start and cannot tell the UI: it still detaches.
#[test]
fn a_race_that_starts_with_the_pipe_already_broken_still_exits_eleven() {
    let mut ui = Ui::admitted("close-hangup");
    let name = format!(
        "vantare-hub-test-rights-{}",
        vantare_services::random_id().expect("endpoint id")
    );
    let rights = FakeRights::serve(&name);
    ui.session.core.watch_rights(&name);
    // The race counts only after a connected, non-live observation.
    until("the rights link is up", || {
        let status = ui.session.core.status(Instant::now());
        let connected = status.rights == protocol::LinkState::Connected;
        ui.session.last = Some(status);
        connected
    });
    rights.live.store(true, Ordering::Release);
    until("the race starts", || ui.session.core.policy().live);
    // Ordered only now: a UI that leaves during admission is refused instead.
    let order = HostToUi::Event {
        event: Event::SimStatus { live: true },
    };
    frame::write(&mut ui.pipe, &order).expect("hang up order");
    until("the UI hangs up", || {
        ui.reader.next::<UiToHost>(&mut ui.pipe).is_err()
    });
    assert!(ui.session.closing.is_none());
    assert_eq!(ui.serve().expect("detach survives the broken pipe"), 11);
    assert!(matches!(ui.session.closing, Some((CloseReason::Live, _))));
    ui.done.set();
    assert!(ui.left());
}

/// The supervisor lets go of the control stdin after the loop has last looked at
/// it: that session is stopping, ignores a detach and gets a plain exit (#2940).
#[test]
fn an_owner_gone_after_the_loops_last_look_gets_a_plain_exit() {
    // `gone`: the first look at the control stdin that finds it closed.
    for (controlled, gone, expected) in [(true, Some(1), 0), (true, None, 11), (false, Some(0), 11)]
    {
        let mut ui = Ui::admitted("close-silent");
        ui.args.controlled = controlled;
        // Overdue, so the loop's first look is also its last.
        ui.close(CloseReason::Live, overdue())
            .expect("close request");
        let looks = Cell::new(0);
        let code = ui.serve_with(|| {
            let look = looks.replace(looks.get() + 1);
            gone.is_some_and(|first| look >= first)
        });
        assert_eq!(code.expect("host end"), expected, "{controlled} {gone:?}");
        ui.done.set();
        assert!(ui.left());
    }
    // A pending X on a paused game, and a UI gone before the loop looks even once.
    let mut ui = Ui::admitted("close-leave");
    ui.args.controlled = true;
    ui.publish(SourceKind::Live, SourceState::Paused, true);
    ui.close(CloseReason::Window, Instant::now())
        .expect("close request");
    assert!(ui.left());
    assert_eq!(ui.serve_with(|| true).expect("host end"), 0);
}

/// Releasing the session and the UI takes a while: an owner that lets go in the
/// meantime still gets a plain exit (#2940).
#[test]
fn an_owner_gone_while_the_ui_is_released_gets_a_plain_exit() {
    for (controlled, expected) in [(true, 0), (false, 11)] {
        let mut ui = Ui::admitted("close-silent");
        ui.args.controlled = controlled;
        ui.close(CloseReason::Live, overdue())
            .expect("close request");
        let process = test_support::process(ui.child.0.id()).expect("UI handle");
        let Ui {
            args,
            session,
            child,
            pipe,
            reader,
            ..
        } = ui;
        // The owner lets go once the UI is reaped: after the loop's own check.
        let code = serve_to_the_end(&args, session, child, pipe, reader, || {
            !test_support::running(&process)
        });
        assert_eq!(code.expect("host end"), expected, "{controlled}");
    }
}

/// The supervisor ends the session over a race close, answered or not.
#[test]
fn the_owners_end_over_a_pending_race_close_is_a_plain_exit() {
    for (mode, asked) in [("close-allow", Instant::now()), ("close-silent", overdue())] {
        let mut ui = Ui::admitted(mode);
        ui.args.controlled = true;
        ui.close(CloseReason::Live, asked).expect("close request");
        assert_eq!(ui.session.exit_code, 11);
        assert_eq!(ui.serve_with(|| true).expect("host end"), 0, "{mode}");
        assert!(matches!(ui.session.closing, Some((CloseReason::Live, _))));
        ui.done.set();
        assert!(ui.left());
    }
}

/// A silence on the session's clock loses the source until a core sends a photo
/// again: a restarted core with no game only greets and beats, so the X closes
/// everything; one that still has the game sends one, and the X detaches (#2940).
#[test]
fn after_a_silent_core_only_a_new_photo_brings_the_source_back() {
    for (has_the_game, expected) in [(false, 0), (true, 11)] {
        let mut ui = Ui::admitted("close-allow");
        ui.publish(SourceKind::Live, SourceState::Paused, true);
        let FakeCore {
            name,
            publisher,
            sequence,
        } = ui.source.take().expect("fake core");
        drop(publisher);
        // Looks a second apart on the injected clock, far quicker than the machine's.
        let mut now = Instant::now();
        assert!((0..100).any(|_| {
            now += Duration::from_secs(1);
            ui.session.core.status(now);
            !ui.session.core.source_connected(now)
        }));
        let heard = ui.session.core.source_activity();
        let mut back = None;
        until("the core comes back", || {
            back = Publisher::new(&name, |_| true).ok();
            back.is_some()
        });
        // Its greeting and a heartbeat reach a host that keeps looking.
        until("the core beats again", || {
            assert!(!ui.session.core.source_connected(now), "no photo yet");
            ui.session.core.source_activity() >= heard + 2
        });
        if has_the_game {
            ui.source = Some(FakeCore {
                name,
                publisher: back.take().expect("fake core"),
                sequence,
            });
            ui.publish(SourceKind::Live, SourceState::Paused, true);
        }
        ui.close(CloseReason::Window, Instant::now())
            .expect("close request");
        assert_eq!(ui.serve().expect("host end"), expected, "{has_the_game}");
        ui.done.set();
        assert!(ui.left());
    }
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
