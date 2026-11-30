//! #2934: the host's exit code per close, with the UI as a real child on the real
//! pipe and the production loop. The supervisor keeps core, overlays and recording
//! only on 11. Built on the characterisation of #2916.
use super::*;
use crate::protocol::Request;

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

struct Ui {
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
    for (reason, live, expected) in [
        (CloseReason::Live, true, 11),
        (CloseReason::Window, true, 11),
        (CloseReason::Window, false, 0),
        (CloseReason::Restart, false, 10),
        (CloseReason::Restart, true, 10),
        (CloseReason::ControlEof, true, 0),
        (CloseReason::ControlEof, false, 0),
    ] {
        let mut ui = Ui::admitted("close-allow");
        ui.session.current.live = live;
        ui.close(reason, Instant::now()).expect("close request");
        assert_eq!(ui.serve().expect("host end"), expected, "{reason:?} {live}");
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
#[test]
fn a_ui_gone_before_its_answer_is_read_does_not_change_the_exit() {
    for (mode, reason, live, expected) in [
        ("close-leave", CloseReason::Live, true, Some(11)),
        ("close-crash", CloseReason::Live, true, Some(11)),
        ("close-leave", CloseReason::Window, true, Some(11)),
        ("close-crash", CloseReason::Window, true, Some(11)),
        ("close-leave", CloseReason::Window, false, Some(0)),
        ("close-crash", CloseReason::Window, false, None),
    ] {
        let mut ui = Ui::admitted(mode);
        ui.session.current.live = live;
        ui.close(reason, Instant::now()).expect("close request");
        assert_eq!(ui.left(), mode == "close-leave");
        match (ui.serve(), expected) {
            (Ok(code), Some(expected)) => assert_eq!(code, expected, "{mode} {reason:?} {live}"),
            (Err(error), None) => assert_eq!(error.kind(), io::ErrorKind::BrokenPipe),
            (result, _) => panic!("{mode} {reason:?} {live}: {result:?}"),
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
    ui.session.current.live = true;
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
    ui.done.set();
    assert!(ui.left());
}

/// Today's boundary, pending #2935: the host only receives the core's
/// `domain::is_live`, so the X over a paused or stalled source still ends the
/// whole session. The GPUI Hub detached there too.
#[test]
fn the_x_detaches_only_while_the_core_reports_live() {
    use vantare_domain::{Snapshot, SourceKind, SourceState, is_live};
    for (state, expected) in [
        (SourceState::Live, 11),
        (SourceState::Paused, 0),
        (SourceState::Stale, 0),
        (SourceState::Waiting, 0),
        (SourceState::Lost, 0),
    ] {
        let mut snapshot = Snapshot::default();
        snapshot.origin.source.kind = SourceKind::Live;
        snapshot.state.source_state = state;
        let mut ui = Ui::admitted("close-allow");
        ui.session.current.live = is_live(&snapshot);
        ui.close(CloseReason::Window, Instant::now())
            .expect("close request");
        assert_eq!(ui.serve().expect("host end"), expected, "{state:?}");
        ui.done.set();
        assert!(ui.left());
    }
}
