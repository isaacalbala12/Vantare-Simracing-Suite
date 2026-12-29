use super::{HostError, HostToUi, Pipe, Request, Session, frame, io};

pub(super) fn dispatch(
    _session: &mut Session,
    pipe: &mut Pipe,
    id: u32,
    request: &Request,
) -> io::Result<()> {
    match request {
        // Solo el anfitrión en Go toca los archivos de ACC.
        Request::AccGet {} | Request::AccEnable {} | Request::AccDisable {} => frame::write(
            pipe,
            &HostToUi::Failure {
                id,
                error: HostError::Unsupported,
            },
        ),
        _ => Err(io::ErrorKind::InvalidInput.into()),
    }
}
