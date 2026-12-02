use super::{
    CloseReason, Event, HostError, HostToUi, Instant, Pipe, RemoteKind, Reply, SaveError, Session,
    frame, io,
};
pub(super) fn settings_response(
    observed: &mut crate::diagnostics::Observed,
    pipe: &mut Pipe,
    id: u32,
    result: Result<crate::settings::SettingsView, SaveError>,
    reply: impl FnOnce(crate::settings::SettingsView) -> Reply,
) -> io::Result<()> {
    let message = match result {
        Ok(value) => HostToUi::Response {
            id,
            result: reply(value),
        },
        Err(error) => HostToUi::Failure {
            id,
            error: match error {
                SaveError::Busy => HostError::Busy,
                SaveError::Conflict(current) => HostError::Conflict { current },
                SaveError::Protected => HostError::Protected,
                SaveError::Io => HostError::Io,
                SaveError::Unsupported => HostError::Unsupported,
            },
        },
    };
    if let HostToUi::Failure { error, .. } = &message {
        observed.note(crate::diagnostics::DiagnosticSection::Settings, error);
    }
    frame::write(pipe, &message)
}
/// Pending close reasons only advance: Window < Restart < Live/owner EOF.
/// The two highest reasons are equivalent; neither resets an existing forced close.
pub(super) fn close_can_advance(current: Option<CloseReason>, next: CloseReason) -> bool {
    let rank = |reason| match reason {
        CloseReason::Window => 0,
        CloseReason::Restart => 1,
        CloseReason::Live | CloseReason::ControlEof => 2,
    };
    current.is_none_or(|current| rank(next) > rank(current))
}
pub(super) fn finish_session(exit_code: u8, cancel: impl FnOnce() -> io::Result<()>) -> u8 {
    let _ = cancel();
    exit_code
}
/// The supervisor keeps the session (core, overlays, recording) and drops only the Hub.
const DETACH: u8 = 11;
/// A stopping session ignores a detach and would go on waiting for a Hub that has
/// already left: once the owner lets go of the control stdin, it is a plain exit
/// (#2940).
pub(super) fn code_for_owner(
    exit_code: u8,
    controlled: bool,
    control_closed: impl FnOnce() -> bool,
) -> u8 {
    if exit_code == DETACH && controlled && control_closed() {
        0
    } else {
        exit_code
    }
}
/// Exit code a close deserves while its answer is not in. An update restart earns
/// its own code only once the UI accepts it.
pub(super) fn close_code(reason: CloseReason, source_connected: bool) -> u8 {
    match reason {
        CloseReason::Live => DETACH,
        CloseReason::Window if source_connected => DETACH,
        CloseReason::Window | CloseReason::Restart | CloseReason::ControlEof => 0,
    }
}
/// A close that only drops the Hub keeps that result even if the UI or its pipe
/// fail meanwhile: a failure would make the supervisor reopen the Hub (#2934).
/// A plain exit stays a plain exit when the supervisor already let go of the
/// control stdin (the session is stopping) and Electron broke the pipe meanwhile:
/// the error would only leave a line in the log (#2946).
pub(super) fn conclude(
    exit_code: u8,
    ended: io::Result<()>,
    owner_released: bool,
) -> io::Result<u8> {
    if exit_code == DETACH || (exit_code == 0 && owner_released) {
        return Ok(exit_code);
    }
    ended.map(|()| exit_code)
}
impl Session {
    pub(super) fn request_remote(
        &mut self,
        id: u32,
        kind: RemoteKind,
        command: vantare_ipc::services_protocol::Command,
    ) -> Result<(), HostError> {
        self.request_remote_at(id, kind, command, Instant::now())
    }
    pub(super) fn request_remote_at(
        &mut self,
        id: u32,
        kind: RemoteKind,
        command: vantare_ipc::services_protocol::Command,
        now: Instant,
    ) -> Result<(), HostError> {
        if id == crate::account::BACKGROUND_ID
            || self.abandoned_deferred.contains(&id)
            || self.remotes.contains_key(&id)
            || self.accepted.contains_key(&id)
            || self.remotes.values().any(|pending| *pending == kind)
        {
            return Err(HostError::Busy);
        }
        self.core.request_at(id, command, now)?;
        self.remotes.insert(id, kind);
        self.accepted.insert(id, now);
        Ok(())
    }
    pub(super) fn continue_import(
        &mut self,
        id: u32,
        kind: RemoteKind,
        command: vantare_ipc::services_protocol::Command,
    ) -> Result<(), HostError> {
        let accepted = *self.accepted.get(&id).ok_or(HostError::Rejected)?;
        self.core.request_continuation(id, command, accepted)?;
        self.remotes.insert(id, kind);
        self.deferred = Some((id, accepted));
        Ok(())
    }

    pub(super) fn validate_service_completion(
        &mut self,
        id: u32,
        result: Result<Option<Reply>, HostError>,
    ) -> Result<Option<Reply>, HostError> {
        let result = match result {
            Ok(None)
                if self.deferred.is_none_or(|(expected, _)| expected != id)
                    || !matches!(self.remotes.get(&id), Some(RemoteKind::Testing(_))) =>
            {
                Err(HostError::Rejected)
            }
            other => other,
        };
        if !matches!(&result, Ok(None)) && self.deferred.is_some_and(|(expected, _)| expected == id)
        {
            self.deferred = None;
        }
        if !matches!(&result, Ok(None)) {
            self.accepted.remove(&id);
        }
        result
    }
    pub(super) fn cancel_pending(&mut self, pipe: &mut Pipe) -> io::Result<()> {
        let analysis = super::analysis::closing(self, pipe);
        let deferred = self.cancel_deferred(pipe);
        analysis.and(deferred)
    }
    /// `current.live` comes from the rights feed and the rest from the photos:
    /// either one is enough.
    fn source_connected(&mut self, now: Instant) -> bool {
        // Always polled: the photo link notices its own silence this way.
        self.core.source_connected(now) || self.current.live
    }
    /// The X earns its code when it is settled, not when it is pressed: the user
    /// accepting it, or the UI leaving before that answer is read (#2935).
    pub(super) fn settle_close(&mut self, now: Instant) {
        if matches!(self.closing, Some((CloseReason::Window, _))) {
            let connected = self.source_connected(now);
            self.exit_code = close_code(CloseReason::Window, connected);
        }
    }
    pub(super) fn request_close(&mut self, pipe: &mut Pipe, reason: CloseReason) -> io::Result<()> {
        self.request_close_at(pipe, reason, Instant::now())
    }
    pub(super) fn request_close_at(
        &mut self,
        pipe: &mut Pipe,
        reason: CloseReason,
        now: Instant,
    ) -> io::Result<()> {
        if !close_can_advance(self.closing.map(|(reason, _)| reason), reason) {
            return Ok(());
        }
        // Set before any write, so a UI that is already leaving cannot change a race
        // close. For the X this is provisional until `settle_close`.
        let connected = self.source_connected(now);
        self.exit_code = close_code(reason, connected);
        self.cancel_pending(pipe)?;
        self.closing = Some((reason, now));
        self.strategy.retire();
        super::calendar::launch_closing(self, pipe)?;
        frame::write(pipe, &HostToUi::CloseRequested { reason })
    }
    pub(super) fn respond_service(
        &mut self,
        pipe: &mut Pipe,
        id: u32,
        result: Result<Option<Reply>, HostError>,
    ) -> io::Result<()> {
        // The reserved background ID belongs to host-owned polling; only its Account event is public.
        if id == crate::account::BACKGROUND_ID {
            return Ok(());
        }
        match result {
            Ok(None) => Ok(()),
            Ok(Some(reply)) => self.respond(
                pipe,
                id,
                Ok(reply),
                crate::diagnostics::DiagnosticSection::Services,
            ),
            Err(error) => self.respond(
                pipe,
                id,
                Err(error),
                crate::diagnostics::DiagnosticSection::Services,
            ),
        }
    }
    pub(super) fn cancel_deferred(&mut self, pipe: &mut Pipe) -> io::Result<()> {
        if let Some((id, _)) = self.deferred.take() {
            // Keep the operation reserved until its abandoned response is retired.
            self.core.cancel_queued(id);
            self.abandoned_deferred.insert(id);
            self.accepted.remove(&id);
            self.respond_service(pipe, id, Err(HostError::CoreUnavailable))?;
        }
        Ok(())
    }
    pub(super) fn expire_deferred(&mut self, pipe: &mut Pipe, now: Instant) -> io::Result<()> {
        if self.deferred.is_some_and(|(_, started)| {
            self.current.services != crate::protocol::LinkState::Connected
                || now.saturating_duration_since(started).as_millis()
                    >= u128::from(crate::protocol::REQUEST_TIMEOUT_MS)
        }) {
            self.cancel_deferred(pipe)?;
        }
        Ok(())
    }
    pub(super) fn send_core(&self, pipe: &mut Pipe) -> io::Result<()> {
        frame::write(
            pipe,
            &HostToUi::Event {
                event: Event::Core {
                    value: self.current.clone(),
                },
            },
        )
    }
    pub(super) fn respond(
        &mut self,
        pipe: &mut Pipe,
        id: u32,
        result: Result<Reply, HostError>,
        section: crate::diagnostics::DiagnosticSection,
    ) -> io::Result<()> {
        let message = match result {
            Ok(result) => HostToUi::Response { id, result },
            Err(error) => {
                self.diagnostic.note(section, &error);
                HostToUi::Failure { id, error }
            }
        };
        frame::write(pipe, &message)
    }
}
