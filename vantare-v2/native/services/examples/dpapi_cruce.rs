//! Sonda de cruce Rust↔Go (#3049): ejecuta las funciones reales del almacén
//! protegido sobre una raíz temporal. Solo datos inventados y red de bucle local.
//! Entrada: lista JSON de órdenes por stdin. Salida: lista JSON de resultados.
use std::io::{Read as _, Write as _};
use std::net::TcpStream;
use std::path::{Path, PathBuf};

use serde_json::{Value, json};
use vantare_services::{
    Result,
    account::{Account, OAuth},
    app::App,
    billing, bridge,
    config::{BuildConfig, OAuthBuild},
    http::Http,
    pilot,
    protocol::Command,
    report, roadmap,
    storage::{Read, Store},
};

fn text<'a>(step: &'a Value, key: &str) -> &'a str {
    step[key].as_str().unwrap_or_default()
}
fn number(step: &Value, key: &str) -> u64 {
    step[key].as_u64().unwrap_or_default()
}
fn url(value: &str) -> url::Url {
    url::Url::parse(value).expect("URL de prueba")
}

fn oauth(step: &Value) -> OAuth {
    serde_json::from_value(step["oauth"].clone()).expect("OAuth de prueba")
}

fn account_view(account: &Account) -> Value {
    json!({
        "session": format!("{:?}", account.session()),
        "identity": account.identity(),
        "profile": account.profile(),
        "needs_sign_in": account.needs_sign_in(),
    })
}

fn state<T: serde::Serialize + serde::de::DeserializeOwned>(
    store: &Store,
    name: &str,
) -> Result<Value> {
    Ok(match store.read::<T>(name)? {
        Read::Value(value) => json!({"read":"value","value":value}),
        Read::Missing => json!({"read":"missing"}),
        Read::Damaged => json!({"read":"damaged"}),
    })
}

/// El navegador: devuelve el código al puerto que abrió el inicio de sesión.
fn login(account: &mut Account, http: &Http, store: &Store, now: u64) -> Result<()> {
    let link = account.begin_login()?;
    let params: std::collections::HashMap<_, _> = link.query_pairs().into_owned().collect();
    let redirect = url(&params["redirect_uri"]);
    let mut socket =
        TcpStream::connect(("127.0.0.1", redirect.port().expect("puerto"))).expect("retorno local");
    write!(
        socket,
        "GET /callback?state={}&code=codigo-inventado HTTP/1.1\r\nHost: localhost\r\n\r\n",
        params["state"]
    )
    .expect("retorno local");
    let exchange = loop {
        if let Some(exchange) = account.poll_login()? {
            break exchange;
        }
    };
    let completion = exchange.run(http, now)?;
    account.complete(completion, store)
}

#[allow(clippy::too_many_lines)] // una orden por rama; repartirlas no aclara nada
fn run(root: &Path, step: &Value) -> Result<Value> {
    let op = text(step, "op");
    // La URL normalizada forma parte del contexto: nombre de carpeta y entropía.
    if op == "url" {
        return Ok(json!(
            vantare_services::config::remote_url(text(step, "url"))?.as_str()
        ));
    }
    if op == "app_start" {
        let config = BuildConfig {
            supabase: step["supabase"].as_str().map(url),
            anon_key: None,
            license_keys: None,
            channel: Some("nightly"),
            native_oauth: None,
        };
        let _app = App::new(config, root.to_path_buf());
        return Ok(json!({}));
    }
    // Camino público hasta NeedsSignIn: la aplicación real renueva y el
    // proveedor rechaza el token de renovación.
    if op == "account_rejected" {
        let config = BuildConfig {
            supabase: Some(url(text(step, "supabase"))),
            anon_key: None,
            license_keys: None,
            channel: Some("nightly"),
            native_oauth: Some(OAuthBuild {
                issuer: url(text(step, "issuer")),
                client_id: text(step, "client").into(),
                redirect_uri: url(text(step, "redirect")),
            }),
        };
        // Un reloj posterior a la caducidad del token.
        let mut app = App::with_clock(config, root.to_path_buf(), || Ok(5000));
        app.enable_loopback_for_test();
        // Renovar exige un núcleo enlazado; el rechazo se guarda sin llamarlo.
        app.attach_core(vantare_ipc::control::CoreLink {
            pipe: "vantare-cruce-sin-nucleo".into(),
            image: std::env::current_exe().expect("ejecutable"),
            nonce: "0".repeat(64),
        });
        let _reply = app.handle(Command::AccountRenew);
        return Ok(json!({}));
    }
    if op == "pilot_state" || op == "pilot_save" {
        let mut local =
            pilot::Local::open(root, step["issuer"].as_str(), step["subject"].as_str())?;
        if op == "pilot_save" {
            let profile = serde_json::from_value(step["profile"].clone()).expect("perfil");
            local.save(profile, number(step, "revision"))?;
        }
        return Ok(serde_json::to_value(local.state()).expect("estado"));
    }
    let store = Store::open(root, text(step, "context"))?;
    let now = number(step, "now");
    let mut http = Http::default();
    http.enable_loopback_for_test();
    Ok(match op {
        "account_login" => {
            let mut account = Account::restore(oauth(step), &store)?;
            login(&mut account, &http, &store, now)?;
            account_view(&account)
        }
        "account_state" => account_view(&Account::restore(oauth(step), &store)?),
        "account_logout" => {
            let mut account = Account::restore(oauth(step), &store)?;
            account.logout(&store)?;
            account_view(&account)
        }
        "discover" => {
            let oauth = OAuth::discover(
                &http,
                url(text(step, "issuer")),
                text(step, "client").into(),
                url(text(step, "redirect")),
            )?;
            store.save("oauth-metadata", &oauth)?;
            json!({})
        }
        "oauth_read" => state::<OAuth>(&store, "oauth-metadata")?,
        "purchase" => {
            let account = Account::restore(oauth(step), &store)?;
            let config = BuildConfig {
                supabase: Some(url(text(step, "supabase"))),
                anon_key: Some("publica-inventada"),
                license_keys: None,
                channel: Some("nightly"),
                native_oauth: None,
            };
            let product = serde_json::from_value(step["product"].clone()).expect("producto");
            json!({"url": billing::purchase(&http, &config, &account, now, &store, product, "sandbox")?})
        }
        "roadmap_refresh" | "roadmap_state" => {
            let mut roadmap = roadmap::Roadmap::restore(&store, now * 1000)?;
            if op == "roadmap_refresh" {
                roadmap.refresh(
                    &http,
                    &url(text(step, "supabase")),
                    "publica-inventada",
                    now,
                    &store,
                )?;
            }
            json!({"publication": roadmap.publication(), "fetched_at": roadmap.fetched_at()})
        }
        "draft_save" => {
            let fields = serde_json::from_value(step["fields"].clone()).expect("campos");
            serde_json::to_value(report::save_draft(&store, fields)?).expect("borrador")
        }
        "draft_load" => serde_json::to_value(report::load_draft(&store)?).expect("borrador"),
        "images_seed" => {
            // Capturar pantalla está prohibido aquí: se codifica una imagen lisa
            // con el codificador real y se guarda como lo hace `capture`.
            let image = image::DynamicImage::new_rgb8(64, 48);
            let shot = report::screenshots::Screenshot::encode(&image)?;
            let mut draft = report::load_draft(&store)?.expect("borrador previo");
            draft.screenshots.push(shot.preview.clone());
            store.save("report-images", &vec![shot])?;
            store.save("report-draft", &draft)?;
            serde_json::to_value(draft).expect("borrador")
        }
        "images_load" => {
            let draft = report::load_draft(&store)?.expect("borrador previo");
            let images = report::screenshots::load(&store, &draft)?;
            serde_json::to_value(images).expect("capturas")
        }
        "report_send" => {
            let account_store = Store::open(root, text(step, "account_context"))?;
            let account = Account::restore(oauth(step), &account_store)?;
            let supabase = url(text(step, "supabase"));
            let config = bridge::Config {
                authorize: supabase
                    .join("functions/v1/native-account-authorize")
                    .expect("ruta"),
                supabase,
                anon_key: "publica-inventada".into(),
            };
            let session = config.authorize(&http, &account, now)?;
            let request = session.request(&http, &config, &account, now);
            let mut reports = report::Reports::restore(&store, now * 1000)?;
            let draft = report::load_draft(&store)?.expect("borrador previo");
            let preview = reports.prepare(
                &request,
                draft,
                report::Environment {
                    channel: "nightly".into(),
                    app_version: "0.0.0".into(),
                    os_version: "Windows".into(),
                    installation: None,
                },
            )?;
            match reports.send(&request, &preview.id, &store) {
                Ok((receipt, draft)) => json!({"receipt": receipt, "draft": format!("{draft:?}")}),
                Err(error) => json!({"send_error": format!("{error:?}")}),
            }
        }
        "report_state" => {
            let reports = report::Reports::restore(&store, now * 1000)?;
            json!({"receipt": reports.receipt(), "draft": reports.confirmed_state(&store)?})
        }
        // Clasificación sin efectos de un documento con el tipo real de lectura.
        "draft_read" => state::<report::Draft>(&store, "report-draft")?,
        "images_read" => state::<Vec<report::screenshots::Screenshot>>(&store, "report-images")?,
        other => panic!("orden desconocida {other}"),
    })
}

fn main() {
    let guard = PathBuf::from(std::env::var_os("VANTARE_NATIVE_DATA_ROOT").expect("raíz temporal"));
    let mut input = String::new();
    std::io::stdin()
        .read_to_string(&mut input)
        .expect("órdenes");
    let steps: Vec<Value> = serde_json::from_str(&input).expect("órdenes");
    let results: Vec<Value> = steps
        .iter()
        .map(|step| {
            let root = PathBuf::from(text(step, "root"));
            assert!(
                root.starts_with(&guard),
                "raíz fuera de la carpeta temporal"
            );
            match run(&root, step) {
                Ok(value) => json!({"ok": value}),
                Err(error) => json!({"error": format!("{error:?}")}),
            }
        })
        .collect();
    println!("{}", serde_json::to_string(&results).expect("resultados"));
}
