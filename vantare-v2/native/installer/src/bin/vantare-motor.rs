#![cfg_attr(windows, windows_subsystem = "windows")]
#[cfg(windows)]
fn main() -> std::process::ExitCode {
    if std::env::args_os().skip(1).eq(["--version"]) {
        let channel = match vantare_installer::CHANNEL {
            "" => "development",
            value => value,
        };
        println!("Vantare Native {} ({channel})", vantare_installer::VERSION);
        return std::process::ExitCode::SUCCESS;
    }
    std::process::ExitCode::from(vantare_installer::motor::entry())
}

#[cfg(not(windows))]
fn main() {}
