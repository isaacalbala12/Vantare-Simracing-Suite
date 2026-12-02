use super::*;
#[test]
fn every_close_reason_pair_only_advances_and_never_repeats_a_forced_close() {
    use protocol::CloseReason::{ControlEof, Live, Restart, Window};
    let reasons = [Window, Restart, Live, ControlEof];
    // Columns: Window, Restart, Live, EOF; rows are the pending reason.
    let advances = [
        [false, true, true, true],
        [false, false, true, true],
        [false, false, false, false],
        [false, false, false, false],
    ];
    for (row, previous) in reasons.iter().copied().enumerate() {
        for (column, next) in reasons.iter().copied().enumerate() {
            let fixture = Fixture::new();
            let mut session = fixture.session();
            let started = Instant::now();
            session.closing = Some((previous, started));
            let mut pipe = Pipe::new(Vec::new());
            session.request_close(&mut pipe, next).unwrap();
            let expected = advances[row][column];
            assert_eq!(
                session_effects::close_can_advance(Some(previous), next),
                expected,
                "{previous:?} -> {next:?}"
            );
            if expected {
                pipe.set_position(0);
                let message: HostToUi = frame::Reader::default().next(&mut pipe).unwrap().unwrap();
                assert_eq!(message, HostToUi::CloseRequested { reason: next });
                assert_eq!(session.closing.map(|(reason, _)| reason), Some(next));
            } else {
                assert!(pipe.get_ref().is_empty(), "{previous:?} -> {next:?}");
                assert_eq!(session.closing, Some((previous, started)));
            }
            let before = session.closing;
            let length = pipe.get_ref().len();
            session.request_close(&mut pipe, next).unwrap();
            assert_eq!(
                session.closing, before,
                "a repeated request cannot reset the deadline"
            );
            assert_eq!(
                pipe.get_ref().len(),
                length,
                "a repeated request cannot send another event"
            );
        }
    }
    for next in reasons {
        assert!(session_effects::close_can_advance(None, next));
    }
}

#[test]
fn a_stopping_session_or_a_restart_replaces_a_pending_detach() {
    use protocol::CloseReason::{ControlEof, Live, Restart, Window};
    let fixture = Fixture::new();
    let args = Args {
        controlled: true,
        pipe: String::new(),
        data: fixture.0.join("hub"),
        layout: fixture.0.join("layout.json"),
        launcher: fixture.0.join("launcher.json"),
        engineer: fixture.0.join("engineer.json"),
        recordings: None,
    };
    for next in [ControlEof, Restart, Live] {
        let mut session = fixture.session();
        session.current.live = true;
        let mut pipe = Pipe::new(Vec::new());
        session.request_close(&mut pipe, Window).unwrap();
        assert_eq!(session.exit_code, 11);
        session.request_close(&mut pipe, next).unwrap();
        assert_eq!(
            session.exit_code,
            if next == Live { 11 } else { 0 },
            "{next:?}"
        );
    }
    // The owner's EOF cannot advance past a race close, but it still means "stop".
    let mut session = fixture.session();
    let mut pipe = Pipe::new(Vec::new());
    session.request_close(&mut pipe, Live).unwrap();
    assert_eq!(session.exit_code, 11);
    assert!(
        session
            .tick(&args, &mut pipe, Instant::now(), || true)
            .unwrap()
    );
    assert_eq!(session.closing.map(|(reason, _)| reason), Some(Live));
    assert_eq!(session.exit_code, 0);
}

#[test]
fn settling_re_decides_only_a_pending_x_with_the_source_at_that_moment() {
    use protocol::CloseReason::{ControlEof, Live, Restart, Window};
    // Every close is asked for with no source, which connects before it settles.
    for (reason, settled) in [(Window, 11), (Live, 11), (Restart, 0), (ControlEof, 0)] {
        let fixture = Fixture::new();
        let mut session = fixture.session();
        let mut pipe = Pipe::new(Vec::new());
        session.request_close(&mut pipe, reason).unwrap();
        session.core.connected = true;
        session.settle_close(Instant::now());
        assert_eq!(session.exit_code, settled, "{reason:?}");
    }
}

#[test]
fn only_a_detach_is_dropped_for_an_owner_that_let_go() {
    for (code, controlled, gone, expected) in [
        (11, true, true, 0),
        (11, true, false, 11),
        (11, false, true, 11),
        (10, true, true, 10),
        (0, true, true, 0),
    ] {
        assert_eq!(
            session_effects::code_for_owner(code, controlled, || gone),
            expected,
            "{code} {controlled} {gone}"
        );
    }
}

#[test]
fn only_a_detaching_close_outlives_a_failed_ending() {
    let failed = || Err(io::Error::from(io::ErrorKind::BrokenPipe));
    assert_eq!(session_effects::conclude(11, failed(), false).unwrap(), 11);
    for code in [0, 10] {
        assert!(session_effects::conclude(code, failed(), false).is_err());
        assert_eq!(
            session_effects::conclude(code, Ok(()), false).unwrap(),
            code
        );
    }
}

#[test]
fn a_broken_pipe_while_the_supervisor_is_stopping_the_session_still_exits_with_zero() {
    let failed = || Err(io::Error::from(io::ErrorKind::BrokenPipe));
    // Stdin released: the session is stopping, so a plain exit stays plain.
    assert_eq!(session_effects::conclude(0, failed(), true).unwrap(), 0);
    // Any other code keeps its failure even then: only a plain exit is excused.
    assert!(session_effects::conclude(10, failed(), true).is_err());
}

#[test]
fn production_tick_replaces_window_with_live_and_eof_and_renews_the_two_second_deadline() {
    for reason in [CloseReason::Live, CloseReason::ControlEof] {
        let fixture = Fixture::new();
        let args = Args {
            controlled: reason == CloseReason::ControlEof,
            pipe: String::new(),
            data: fixture.0.join("hub"),
            layout: fixture.0.join("layout.json"),
            launcher: fixture.0.join("launcher.json"),
            engineer: fixture.0.join("engineer.json"),
            recordings: None,
        };
        let mut session = fixture.session();
        let waiting = protocol::CoreStatus {
            rights: protocol::LinkState::Connected,
            ..Default::default()
        };
        session.last = Some(waiting.clone());
        session.core.status = protocol::CoreStatus {
            live: reason == CloseReason::Live,
            ..waiting
        };
        let started = Instant::now();
        let now = started + Duration::from_secs(10);
        session.closing = Some((CloseReason::Window, started));
        let mut pipe = Pipe::new(Vec::new());
        assert!(session.tick(&args, &mut pipe, now, || true).unwrap());
        assert_eq!(session.closing, Some((reason, now)));
        assert!(
            session
                .tick(&args, &mut pipe, now + Duration::from_secs(2), || true)
                .unwrap()
        );
        assert!(
            !session
                .tick(&args, &mut pipe, now + Duration::from_millis(2001), || true)
                .unwrap()
        );
        assert_eq!(
            session.closing,
            Some((reason, now)),
            "repeated priority must not renew the deadline"
        );
        pipe.set_position(0);
        let mut reader = frame::Reader::default();
        let mut emitted = Vec::new();
        loop {
            match reader.next::<HostToUi>(&mut pipe) {
                Ok(Some(HostToUi::CloseRequested { reason })) => emitted.push(reason),
                Ok(_) => {}
                Err(error) if error.kind() == io::ErrorKind::UnexpectedEof => break,
                Err(error) => panic!("{error}"),
            }
        }
        assert_eq!(emitted, vec![reason]);
    }
}
