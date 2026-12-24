//! El sitio que da el Hub a cada widget (`hub-host/data/widget-defaults.json`) y las
//! disposiciones antiguas del repositorio. La comparación con el programa actual,
//! ejecutado, es de la revisión 4 (#3048): `evidence/isa-3048/revision-4/tamanos.txt`.
use vantare_domain::widget_settings::Kind;
use vantare_ipc::layout::Layout;

use super::*;
use crate::comun::obra::PAUSA;
use crate::datos::disposicion::instancias;

/// Con los ajustes y el tamaño de fábrica del Hub todo sale al 100 % y entero.
#[test]
fn lo_de_fabrica_del_hub_sale_al_cien_por_cien() {
    let texto = include_str!("../../../../hub-host/data/widget-defaults.json");
    let todo: serde_json::Value = serde_json::from_str(texto).expect("json");
    for d in todos() {
        let suyo = &todo["widgets"][d.tipo.name()];
        let ajustes: Settings = serde_json::from_value(suyo["settings"].clone()).expect("ajustes");
        assert_eq!(ajustes.kind(), d.tipo);
        let (ancho, alto) = estrenar(d, &ajustes, Preferences::default()).tamano();
        let hub = |campo: &str| suyo["size"][campo].as_f64().expect("tamaño");
        assert!(
            (f64::from(ancho) - hub("width")).abs() < 0.51,
            "{:?}: {ancho}",
            d.tipo
        );
        // El Hub no guarda el hueco del aviso de pausa.
        assert!(
            (f64::from(alto - PAUSA) - hub("height")).abs() < 0.51,
            "{:?}: {alto}",
            d.tipo
        );
    }
}

#[test]
fn las_disposiciones_antiguas_se_leen() {
    let tipos: Vec<Kind> = todos().iter().map(|d| d.tipo).collect();
    for (texto, hay) in [
        (include_str!("../../../../ui/fixtures/layout.json"), 3),
        (
            include_str!("../../../../ui/fixtures/layouts/native-beta-v0.0.975.json"),
            3,
        ),
        (
            include_str!("../../../../ui/fixtures/layouts/v2-bridge.json"),
            0,
        ),
        (
            include_str!("../../../../packaging/fixtures/layout.golden.json"),
            4,
        ),
    ] {
        let layout: Layout = serde_json::from_str(texto).expect("disposición");
        assert_eq!(instancias(&layout, &tipos).len(), hay);
    }
}
