use super::{HostError, HostToUi, Pipe, Request, Session, frame, io};

/// El Ingeniero solo lo sirve el anfitrión en Go, que es el que se instala.
pub(super) fn dispatch(
    _session: &mut Session,
    pipe: &mut Pipe,
    id: u32,
    request: &Request,
) -> io::Result<()> {
    match request {
        Request::EngineerGet {}
        | Request::EngineerSave { .. }
        | Request::EngineerRestart {}
        | Request::EngineerPreview { .. }
        | Request::EngineerHistoryList {}
        | Request::EngineerHistoryGet { .. } => frame::write(
            pipe,
            &HostToUi::Failure {
                id,
                error: HostError::Unsupported,
            },
        ),
        _ => Err(io::ErrorKind::InvalidInput.into()),
    }
}
#[allow(
    clippy::unnecessary_wraps,
    reason = "Topic callbacks share an IO-capable signature; only the Go host publishes it"
)]
pub(super) fn subscribe(
    _session: &mut Session,
    _pipe: &mut Pipe,
    _topic: crate::protocol::Topic,
) -> io::Result<()> {
    Ok(())
}
