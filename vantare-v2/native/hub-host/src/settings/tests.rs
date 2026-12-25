use super::*;
use std::{fs, path::PathBuf};
struct Root(PathBuf);
impl Root {
    fn new() -> Self {
        let base = std::env::var_os("VANTARE_HUB_QA_ROOT").map_or_else(
            || std::env::temp_dir().join("vantare-hub-settings"),
            PathBuf::from,
        );
        // Random name + exclusive creation: a leftover from a killed run never leaks state in.
        let root = base.join(vantare_services::random_id().expect("QA entropy"));
        fs::create_dir_all(&base).expect("QA base");
        fs::create_dir(&root).expect("QA root");
        Self(root)
    }
    fn settings(&self) -> Settings {
        Settings {
            store: store::Store::load(&self.0, false),
            #[cfg(windows)]
            layout: layout::Layout::open(self.0.join("layout.json")),
            root: self.0.clone(),
            layout_preexisted: false,
            installation: None,
        }
    }
}
impl Drop for Root {
    fn drop(&mut self) {
        let target = self.0.canonicalize().expect("owned QA root");
        let parent = self
            .0
            .parent()
            .expect("QA parent")
            .canonicalize()
            .expect("QA base");
        assert!(target.starts_with(&parent) && target != parent);
        // Best effort: a panic inside Drop would abort and hide the test failure.
        let _ = fs::remove_dir_all(target);
    }
}
#[test]
fn frozen_fixtures_are_compatible_without_changing_their_legacy_documents() {
    let root = Root::new();
    for (name, bytes) in [
        (
            "general.json",
            include_bytes!("../../../hub/fixtures/settings-v1/general.json").as_slice(),
        ),
        (
            "appearance.json",
            include_bytes!("../../../hub/fixtures/settings-v1/appearance.json").as_slice(),
        ),
        (
            "hub-zoom.json",
            include_bytes!("../../../hub/fixtures/settings-v1/hub-zoom.json").as_slice(),
        ),
    ] {
        fs::write(root.0.join(name), bytes).expect("fixture");
    }
    let view = root.settings().view();
    assert_eq!(view.general.density, Density::Compact);
    assert_eq!(view.appearance.palette, Palette::Classic);
    assert_eq!(view.zoom, 125);
    assert_eq!(
        fs::read(root.0.join("appearance.json")).expect("legacy"),
        include_bytes!("../../../hub/fixtures/settings-v1/appearance.json").as_slice()
    );
}
#[test]
fn retry_preserves_the_other_writers_decision_and_commits_the_requested_field() {
    let root = Root::new();
    let mut settings = root.settings();
    let revision = settings.view().revision;
    let path = root.0.join("hub-settings.json");
    let mut external: serde_json::Value =
        serde_json::from_slice(&fs::read(&path).expect("document")).expect("json");
    external["general"]["updates"] = false.into();
    fs::write(
        &path,
        serde_json::to_vec(&external).expect("external writer"),
    )
    .expect("write");
    let Err(SaveError::Conflict(current)) =
        settings.update(SettingsPatch::Minimized(true), &revision)
    else {
        panic!("conflict expected")
    };
    assert!(current.can_retry);
    assert!(!current.general.updates);
    let saved = settings.retry().expect("retry");
    assert!(saved.general.minimized);
    assert!(!saved.general.updates);
    let persisted: serde_json::Value =
        serde_json::from_slice(&fs::read(path).expect("saved")).expect("json");
    assert_eq!(persisted["general"]["updates"], false);
    assert_eq!(persisted["general"]["minimized"], true);
}
#[test]
fn future_document_is_protected_and_remains_byte_exact_after_attempted_save() {
    let root = Root::new();
    let path = root.0.join("hub-settings.json");
    let original = br#"{"version":999}"#;
    fs::write(&path, original).expect("future document");
    let mut settings = root.settings();
    let view = settings.view();
    assert!(view.protected);
    assert!(matches!(
        settings.update(SettingsPatch::Zoom(125), &view.revision),
        Err(SaveError::Protected)
    ));
    assert_eq!(
        fs::read(path).expect("protected preserved"),
        original.as_slice()
    );
}
#[test]
fn web_settings_scenes_follow_the_rust_view_contract() {
    for scene in [
        include_str!("../../../../hub-web/fixtures/settings-base.json"),
        include_str!("../../../../hub-web/fixtures/settings-protected.json"),
    ] {
        let view: SettingsView = serde_json::from_str(scene).expect("scene");
        assert_eq!(view.zoom, 100);
    }
}

#[test]
fn discarding_a_conflict_forgets_only_the_pending_intent_and_preserves_the_winner() {
    let root = Root::new();
    let mut settings = root.settings();
    let revision = settings.view().revision;
    let mut external = root.settings();
    external
        .update(SettingsPatch::Updates(false), &revision)
        .expect("external winner");
    assert!(matches!(
        settings.update(SettingsPatch::Minimized(true), &revision),
        Err(SaveError::Conflict(_))
    ));
    let path = root.0.join("hub-settings.json");
    let before = fs::read(&path).expect("winner");
    let discarded = settings.discard();
    assert!(!discarded.can_retry);
    assert!(!discarded.general.minimized);
    assert!(!discarded.general.updates);
    assert_eq!(fs::read(path).expect("unchanged"), before);
    assert_eq!(settings.retry().expect("no old intent"), discarded);
}

#[cfg(windows)]
#[test]
fn existing_layout_owns_motion_and_conflicts_preserve_other_overlay_preferences() {
    let root = Root::new();
    let path = root.0.join("layout.json");
    let initial = serde_json::json!({"version":2,"instances":[],"reducedMotion":true,"extensions":{"qa":"preserve me"}});
    fs::write(&path, serde_json::to_vec(&initial).expect("layout")).expect("fixture");
    let mut settings = root.settings();
    assert!(settings.view().appearance.reduced_motion);
    let revision = settings.view().revision;
    let preferences = root.0.join("hub-settings.json");
    let untouched = fs::read(&preferences).expect("migrated preferences");
    let mut external = initial;
    external["hideOffTrack"] = true.into();
    fs::write(&path, serde_json::to_vec(&external).expect("winner")).expect("concurrent write");
    assert!(matches!(
        settings.update(SettingsPatch::ReducedMotion(false), &revision),
        Err(SaveError::Conflict(_))
    ));
    let saved = settings.retry().expect("motion retry");
    assert!(!saved.appearance.reduced_motion);
    let document: serde_json::Value =
        serde_json::from_slice(&fs::read(path).expect("persisted")).expect("layout");
    assert_eq!(document["hideOffTrack"], true);
    assert_eq!(document["reducedMotion"], false);
    assert_eq!(document["extensions"]["qa"], "preserve me");
    assert_eq!(
        fs::read(preferences).expect("preferences preserved"),
        untouched
    );
}

#[test]
fn mock_scene_matches_the_native_default_projection() {
    let mut fixture: SettingsView = serde_json::from_str(include_str!(
        "../../../../hub-web/fixtures/settings-base.json"
    ))
    .expect("view fixture");
    let default = crate::protocol::bindings::settings_sample();
    // Build identity varies by channel; all preferences and view defaults must match.
    fixture.version.clone_from(&default.version);
    assert_eq!(fixture, default);
}

#[cfg(windows)]
#[test]
fn motion_only_changes_its_field_and_preserves_opaque_layout_bytes() {
    let root = Root::new();
    let path = root.0.join("layout.json");
    let original=br#"{"version":2,"instances":[],"reducedMotion":true,"extensions":{ "precise" : 1.000000000000000000001, "opaque" : [true, null] }}"#;
    fs::write(&path, original).expect("opaque fixture");
    let mut settings = root.settings();
    let revision = settings.view().revision;
    settings
        .update(SettingsPatch::ReducedMotion(false), &revision)
        .expect("save motion");
    let saved = String::from_utf8(fs::read(path).expect("saved")).expect("utf8");
    assert!(saved.contains(r#"{ "precise" : 1.000000000000000000001, "opaque" : [true, null] }"#));
    assert!(saved.contains(r#""reducedMotion":false"#));
}
#[cfg(windows)]
#[test]
fn malformed_or_future_layouts_stay_byte_exact_after_attempted_motion_save() {
    let root = Root::new();
    let path = root.0.join("layout.json");
    for original in [
        br#"{"version":999,"instances":[],"reducedMotion":true}"#.as_slice(),
        br#"{"version":1,"instances":[],"reducedMotion":true}"#.as_slice(),
        br#"{"version":2,"instances":[],"reducedMotion":"true"}"#.as_slice(),
        br#"{"version":2,"version":2,"instances":[],"reducedMotion":true}"#.as_slice(),
        br#"{"version":2,"instances":[],"extensions":{},"extensions":{},"reducedMotion":true}"#
            .as_slice(),
    ] {
        fs::write(&path, original).expect("protected fixture");
        let mut settings = root.settings();
        let revision = settings.view().revision;
        assert!(matches!(
            settings.update(SettingsPatch::ReducedMotion(false), &revision),
            Err(SaveError::Protected)
        ));
        assert_eq!(fs::read(&path).expect("protected bytes"), original);
    }
}

#[cfg(windows)]
#[test]
fn track_conflict_retries_only_intent_and_preserves_widget_overrides() {
    let root = Root::new();
    let path = root.0.join("layout.json");
    let initial = r#"{"version":1,"instances":[],"performance":{"level":"balanced","widgets":{"delta":4}},"extensions":{"opaque":1.0000000000000000001}}"#;
    fs::write(&path, initial).expect("fixture");
    let mut settings = root.settings();
    let revision = settings.view().revision;
    fs::write(&path, initial.replace("balanced", "high")).expect("winner");
    assert!(matches!(
        settings.update(
            SettingsPatch::Performance(track::PerformanceLevel::Economy),
            &revision
        ),
        Err(SaveError::Conflict(_))
    ));
    let saved = settings.retry().expect("retry");
    assert_eq!(saved.track.level, track::PerformanceLevel::Economy);
    assert!(saved.track.customized);
    assert_eq!(saved.track.custom_widgets, 1);
    let raw = fs::read_to_string(&path).expect("saved");
    assert!(raw.contains("1.0000000000000000001"));
    let document: serde_json::Value = serde_json::from_str(&raw).expect("JSON");
    assert_eq!(document["performance"]["widgets"]["delta"], 4);
    settings
        .update(SettingsPatch::HideOffTrack(true), &saved.revision)
        .expect("hide");
    assert!(settings.view().track.hide_off_track);
}
#[cfg(windows)]
#[test]
fn track_never_creates_missing_layout_or_rewrites_future_or_invalid_performance() {
    let root = Root::new();
    let mut settings = root.settings();
    let revision = settings.view().revision;
    let path = root.0.join("layout.json");
    assert!(!settings.view().track.exists);
    assert!(!settings.view().general.onboarding_completed);
    for patch in [
        SettingsPatch::HideOffTrack(true),
        SettingsPatch::Performance(track::PerformanceLevel::Economy),
    ] {
        assert!(matches!(
            settings.update(patch, &revision),
            Err(SaveError::Protected)
        ));
        assert!(!path.exists(), "only the core may seed starter_layout");
    }
    settings
        .update(SettingsPatch::ReducedMotion(true), &revision)
        .expect("Hub appearance fallback");
    assert!(!path.exists());
    assert!(!root.settings().view().general.onboarding_completed);
    for bytes in [
        r#"{"version":99,"instances":[]}"#,
        r#"{"version":1,"instances":[],"performance":{"level":"future"}}"#,
        r#"{"version":1,"instances":[],"performance":{"widgets":{"delta":999}}}"#,
    ] {
        fs::write(&path, bytes).expect("protected fixture");
        let mut settings = root.settings();
        let revision = settings.view().revision;
        assert!(settings.view().track.protected);
        assert!(matches!(
            settings.update(SettingsPatch::HideOffTrack(false), &revision),
            Err(SaveError::Protected)
        ));
        assert_eq!(fs::read_to_string(&path).expect("unchanged"), bytes);
    }
}

#[cfg(windows)]
#[test]
fn busy_layout_retains_the_intent_and_retries_after_the_lock_is_released() {
    let root = Root::new();
    let path = root.0.join("layout.json");
    fs::write(&path, br#"{"version":1,"instances":[]}"#).expect("existing core fixture");
    let mut settings = root.settings();
    let revision = settings.view().revision;
    let lock = fs::OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .open(root.0.join("layout.json.lock"))
        .expect("lock file");
    lock.lock().expect("hold cooperative lock");
    assert!(matches!(
        settings.update(SettingsPatch::HideOffTrack(true), &revision),
        Err(SaveError::Busy)
    ));
    assert!(settings.view().can_retry);
    lock.unlock().expect("release lock");
    assert!(settings.retry().expect("retry").track.hide_off_track);
}

#[test]
fn writer_bytes_hub_settings_and_appearance_are_typed_and_feature_independent() {
    let root = Root::new();
    let mut expected: serde_json::Value = serde_json::from_slice(include_bytes!(
        "../../fixtures/writer-bytes/hub-settings.json"
    ))
    .unwrap();
    expected["zoom"] = serde_json::json!(100);
    expected["appearance"]["contrast"] = serde_json::json!(100);
    fs::write(
        root.0.join("hub-settings.json"),
        serde_json::to_vec(&expected).unwrap(),
    )
    .unwrap();
    let mut settings = root.settings();
    settings.store.save_zoom(125).unwrap();
    settings
        .store
        .save_appearance(AppearanceSettings {
            contrast: 110,
            ..AppearanceSettings::default()
        })
        .unwrap();
    assert_eq!(
        fs::read(root.0.join("hub-settings.json")).unwrap(),
        include_bytes!("../../fixtures/writer-bytes/hub-settings.json")
    );
    assert_eq!(
        fs::read(root.0.join("appearance.json")).unwrap(),
        include_bytes!("../../fixtures/writer-bytes/appearance.json")
    );
}

#[test]
fn a_new_configuration_enables_windows_notifications_and_persists_the_choice() {
    let root = Root::new();
    let settings = root.settings();
    assert!(settings.view().general.toasts);
    assert!(settings.windows_notifications_enabled());
    let saved: serde_json::Value =
        serde_json::from_slice(&fs::read(root.0.join(store::FILE)).unwrap()).unwrap();
    assert_eq!(saved["general"]["toasts"], true);
    assert!(root.settings().view().general.toasts);
}
#[test]
fn saved_disabled_or_absent_toasts_are_not_changed_by_loading_or_an_unrelated_save() {
    for absent in [false, true] {
        let root = Root::new();
        let mut doc = serde_json::to_value(store::Document::default()).unwrap();
        if absent {
            doc["general"].as_object_mut().unwrap().remove("toasts");
        } else {
            doc["general"]["toasts"] = false.into();
        }
        let bytes = serde_json::to_vec(&doc).unwrap();
        let path = root.0.join(store::FILE);
        fs::write(&path, &bytes).unwrap();
        let mut settings = root.settings();
        assert!(!settings.view().general.toasts);
        assert!(!settings.windows_notifications_enabled());
        assert_eq!(fs::read(&path).unwrap(), bytes);
        let revision = settings.view().revision;
        settings
            .update(SettingsPatch::Minimized(true), &revision)
            .unwrap();
        assert!(!root.settings().view().general.toasts);
    }
}
#[test]
fn legacy_general_without_toasts_keeps_the_preexisting_disabled_default() {
    let root = Root::new();
    let bytes = br#"{"updates":true,"launcher":true}"#;
    fs::write(root.0.join("general.json"), bytes).unwrap();
    assert!(!root.settings().view().general.toasts);
    assert_eq!(fs::read(root.0.join("general.json")).unwrap(), bytes);
}

#[test]
fn old_document_defaults_recording_on_and_next_save_writes_it_without_version_change() {
    let root = Root::new();
    let mut doc = serde_json::to_value(store::Document::default()).unwrap();
    doc["general"].as_object_mut().unwrap().remove("grabacion");
    let path = root.0.join(store::FILE);
    fs::write(&path, serde_json::to_vec(&doc).unwrap()).unwrap();
    let mut settings = root.settings();
    assert!(settings.view().general.grabacion);
    assert!(!settings.view().protected);
    let revision = settings.view().revision;
    settings
        .update(SettingsPatch::Minimized(true), &revision)
        .unwrap();
    let saved: serde_json::Value = serde_json::from_slice(&fs::read(path).unwrap()).unwrap();
    assert_eq!(saved["version"], 2);
    assert_eq!(saved["general"]["grabacion"], true);
}

#[test]
fn recording_choice_round_trips_through_settings_wire_and_store() {
    let root = Root::new();
    let document = store::Document {
        general: Preferences {
            onboarding_completed: true,
            density: Density::Compact,
            minimized: true,
            updates: false,
            launcher: false,
            toasts: false,
            ..Default::default()
        },
        appearance: AppearanceSettings {
            contrast: 110,
            ..Default::default()
        },
        zoom: 125,
        ..Default::default()
    };
    fs::write(
        root.0.join(store::FILE),
        serde_json::to_vec(&document).unwrap(),
    )
    .unwrap();
    let mut settings = root.settings();
    assert!(settings.view().general.grabacion);
    for enabled in [false, true] {
        let before = serde_json::to_value(settings.view()).unwrap();
        let patch: SettingsPatch =
            serde_json::from_value(serde_json::json!({"field":"grabacion", "value":enabled}))
                .unwrap();
        let revision = settings.view().revision;
        let view = settings.update(patch, &revision).unwrap();
        assert_eq!(view.general.grabacion, enabled);
        assert_eq!(root.settings().view().general.grabacion, enabled);
        let wire = serde_json::to_value(&view).unwrap();
        assert_eq!(wire["general"]["grabacion"], enabled);
        let mut expected = before;
        expected["general"]["grabacion"] = enabled.into();
        expected["revision"] = wire["revision"].clone();
        assert_eq!(wire, expected, "only the choice and CAS revision change");
        assert_eq!(serde_json::to_value(root.settings().view()).unwrap(), wire);
    }
}

#[test]
fn recording_patch_cannot_change_a_protected_document_or_its_other_fields() {
    let root = Root::new();
    let mut document = serde_json::to_value(store::Document::default()).unwrap();
    document["version"] = 99.into();
    let bytes = serde_json::to_vec(&document).unwrap();
    let path = root.0.join(store::FILE);
    fs::write(&path, &bytes).unwrap();
    let mut settings = root.settings();
    let before = settings.view();
    assert!(before.protected);
    assert!(
        settings
            .update(SettingsPatch::Grabacion(false), &before.revision)
            .is_err()
    );
    assert_eq!(
        serde_json::to_value(settings.view()).unwrap(),
        serde_json::to_value(before).unwrap()
    );
    assert_eq!(fs::read(path).unwrap(), bytes);
}

#[test]
fn legacy_v1_general_without_recording_migrates_to_v2_with_recording_enabled() {
    let root = Root::new();
    let general = serde_json::json!({
        "onboarding_completed": true,
        "density": "compact",
        "minimized": true,
        "updates": false,
        "launcher": false,
        "toasts": true
    });
    let bytes = serde_json::to_vec(&general).unwrap();
    let legacy = root.0.join("general.json");
    fs::write(&legacy, &bytes).unwrap();
    let view = root.settings().view();
    assert!(view.general.grabacion);
    assert!(!view.general.analisis_beta);
    assert!(!view.protected);
    let saved: serde_json::Value =
        serde_json::from_slice(&fs::read(root.0.join(store::FILE)).unwrap()).unwrap();
    let mut expected = general;
    expected["grabacion"] = true.into();
    expected["analisisBeta"] = false.into();
    expected["obs"] = false.into();
    assert_eq!(saved["version"], 2);
    assert_eq!(saved["general"], expected);
    assert_eq!(fs::read(legacy).unwrap(), bytes);
}

#[test]
fn analysis_beta_defaults_off_and_round_trips_through_cas() {
    let root = Root::new();
    let mut doc = serde_json::to_value(store::Document::default()).unwrap();
    let general = doc["general"].as_object_mut().unwrap();
    assert_eq!(general.remove("analisisBeta"), Some(false.into()));
    let file = root.0.join(store::FILE);
    fs::write(&file, serde_json::to_vec(&doc).unwrap()).unwrap();
    let mut settings = root.settings();
    assert!(!settings.view().general.analisis_beta);
    assert!(!settings.view().protected);
    assert!(
        serde_json::from_value::<SettingsPatch>(
            serde_json::json!({"field":"analisisBeta","value":"true"})
        )
        .is_err()
    );
    for enabled in [true, false] {
        let before = serde_json::to_value(settings.view()).unwrap();
        let patch =
            serde_json::from_value(serde_json::json!({"field":"analisisBeta","value":enabled}))
                .unwrap();
        let view = settings.update(patch, &settings.view().revision).unwrap();
        let wire = serde_json::to_value(view).unwrap();
        let mut expected = before;
        expected["general"]["analisisBeta"] = enabled.into();
        expected["revision"] = wire["revision"].clone();
        assert_eq!(wire, expected);
        assert_eq!(serde_json::to_value(root.settings().view()).unwrap(), wire);
    }
}

#[test]
fn wrong_typed_general_flags_fall_back_to_defaults_like_recording() {
    // Both fields take the same recoverable path: the damaged bytes are copied
    // aside, the view falls back to defaults with `warning` and the original
    // file is not rewritten until the next save.
    for field in ["grabacion", "analisisBeta"] {
        for bad in [serde_json::json!("x"), serde_json::json!(null), serde_json::json!(0)] {
            let root = Root::new();
            let mut doc = serde_json::to_value(store::Document::default()).unwrap();
            doc["general"][field] = bad.clone();
            let bytes = serde_json::to_vec(&doc).unwrap();
            let path = root.0.join(store::FILE);
            fs::write(&path, &bytes).unwrap();
            let view = root.settings().view();
            assert!(!view.protected, "{field}={bad}");
            assert!(view.warning, "{field}={bad}");
            assert!(view.general.grabacion);
            assert!(!view.general.analisis_beta);
            assert_eq!(fs::read(&path).unwrap(), bytes, "{field}={bad}");
        }
    }
}

fn document_with_future_fields() -> serde_json::Value {
    let future = serde_json::json!({"a": [1, null, {"b": false}], "c": null, "d": 1.5});
    let mut doc = serde_json::to_value(store::Document::default()).unwrap();
    doc["futureRoot"] = future.clone();
    doc["general"]["futureGeneral"] = future.clone();
    doc["appearance"]["futureAppearance"] = future;
    doc
}

#[test]
fn future_fields_at_every_level_are_read_without_protection_and_survive_a_save() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    let doc = document_with_future_fields();
    fs::write(&path, serde_json::to_vec_pretty(&doc).unwrap()).unwrap();
    let mut settings = root.settings();
    let view = settings.view();
    assert!(!view.protected && !view.warning);
    for patch in [
        SettingsPatch::Updates(false),
        SettingsPatch::Contrast(110),
        SettingsPatch::Zoom(125),
    ] {
        let revision = settings.view().revision;
        settings.update(patch, &revision).unwrap();
    }
    let saved: serde_json::Value = serde_json::from_slice(&fs::read(&path).unwrap()).unwrap();
    let mut expected = doc;
    expected["general"]["updates"] = false.into();
    expected["appearance"]["contrast"] = 110.into();
    expected["zoom"] = 125.into();
    assert_eq!(saved, expected);
    assert!(!root.settings().view().protected);
}

#[test]
fn known_fields_keep_their_order_when_future_fields_follow_them() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    fs::write(&path, serde_json::to_vec(&document_with_future_fields()).unwrap()).unwrap();
    let mut settings = root.settings();
    let revision = settings.view().revision;
    settings.update(SettingsPatch::Zoom(110), &revision).unwrap();
    let text = fs::read_to_string(&path).unwrap();
    let at = |key: &str| text.find(&format!("\"{key}\"")).unwrap();
    assert!(at("version") < at("general") && at("general") < at("onboarding_completed"));
    assert!(at("analisisBeta") < at("futureGeneral"));
    assert!(at("reducedMotion") < at("futureAppearance"));
    assert!(at("zoom") < at("futureRoot"));
}

#[test]
fn a_known_field_with_the_wrong_type_is_still_rejected_next_to_future_fields() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    let mut doc = document_with_future_fields();
    doc["general"]["density"] = "huge".into();
    let bytes = serde_json::to_vec(&doc).unwrap();
    fs::write(&path, &bytes).unwrap();
    let view = root.settings().view();
    assert!(view.warning);
    assert_eq!(view.general.density, Density::Balanced);
    assert_eq!(fs::read(&path).unwrap(), bytes);
}

#[test]
fn a_newer_document_version_stays_protected_even_with_future_fields() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    let mut doc = document_with_future_fields();
    doc["version"] = 999.into();
    let bytes = serde_json::to_vec(&doc).unwrap();
    fs::write(&path, &bytes).unwrap();
    let mut settings = root.settings();
    let view = settings.view();
    assert!(view.protected);
    assert!(matches!(
        settings.update(SettingsPatch::Zoom(125), &view.revision),
        Err(SaveError::Protected)
    ));
    assert_eq!(fs::read(&path).unwrap(), bytes);
}

#[test]
fn a_conflict_retry_keeps_the_future_fields_of_the_winning_writer() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    let mut settings = root.settings();
    let revision = settings.view().revision;
    let mut winner = document_with_future_fields();
    winner["general"]["launcher"] = false.into();
    fs::write(&path, serde_json::to_vec_pretty(&winner).unwrap()).unwrap();
    // Parche con la revisión vieja del primer cargado: conflicto y reintento.
    assert!(matches!(
        settings.update(SettingsPatch::Updates(false), &revision),
        Err(SaveError::Conflict(_))
    ));
    settings.retry().unwrap();
    let saved: serde_json::Value = serde_json::from_slice(&fs::read(&path).unwrap()).unwrap();
    assert_eq!(saved["general"]["futureGeneral"], winner["general"]["futureGeneral"]);
    assert_eq!(saved["futureRoot"], winner["futureRoot"]);
    assert_eq!(saved["general"]["launcher"], false);
    assert_eq!(saved["general"]["updates"], false);
}

#[test]
fn future_residue_is_saved_sorted_with_exact_bytes() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    let mut doc = serde_json::to_string(&store::Document::default()).unwrap();
    doc.pop();
    doc.push_str(r#","futureRoot":{"zeta":1,"alpha":{"y":[{"d":1,"c":2}],"b":null}}}"#);
    fs::write(&path, doc).unwrap();
    let mut settings = root.settings();
    let revision = settings.view().revision;
    settings.update(SettingsPatch::Zoom(125), &revision).unwrap();
    let expected = r#"{
  "version": 2,
  "general": {
    "onboarding_completed": true,
    "density": "balanced",
    "minimized": false,
    "updates": true,
    "launcher": true,
    "toasts": true,
    "grabacion": true,
    "analisisBeta": false,
    "obs": false
  },
  "appearance": {
    "palette": "vantare",
    "scheme": "dark",
    "contrast": 100,
    "glassOpacity": 80,
    "interfaceFont": "inter",
    "monoFont": "cascadia",
    "reducedMotion": false
  },
  "zoom": 125,
  "futureRoot": {
    "alpha": {
      "b": null,
      "y": [
        {
          "c": 2,
          "d": 1
        }
      ]
    },
    "zeta": 1
  }
}"#;
    assert_eq!(fs::read_to_string(&path).unwrap(), expected);
}

#[test]
fn a_startup_member_in_general_is_kept_as_unknown_and_never_read() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    let mut doc = serde_json::to_value(store::Document::default()).unwrap();
    doc["general"]["startup"] = true.into();
    fs::write(&path, serde_json::to_vec(&doc).unwrap()).unwrap();
    let mut settings = root.settings();
    let view = settings.view();
    assert!(!view.protected && !view.warning);
    assert!(!view.general.startup);
    settings.update(SettingsPatch::Zoom(125), &view.revision).unwrap();
    let saved: serde_json::Value = serde_json::from_slice(&fs::read(&path).unwrap()).unwrap();
    assert_eq!(saved["general"]["startup"], true);
}

#[test]
fn v1_files_with_unknown_fields_stay_strict_and_are_not_carried_into_v2() {
    let root = Root::new();
    fs::write(
        root.0.join("general.json"),
        br#"{"density":"compact","futureField":1}"#,
    )
    .unwrap();
    let view = root.settings().view();
    assert!(view.warning);
    assert_eq!(view.general.density, Density::Balanced);
    if let Ok(bytes) = fs::read(root.0.join(store::FILE)) {
        assert!(!String::from_utf8(bytes).unwrap().contains("futureField"));
    }
}

#[test]
fn a_winner_that_changes_or_removes_the_residue_replaces_the_loaded_one() {
    let root = Root::new();
    let path = root.0.join(store::FILE);
    let mut loaded = serde_json::to_value(store::Document::default()).unwrap();
    loaded["futureA"] = 1.into();
    loaded["futureB"] = 1.into();
    loaded["general"]["futureG"] = 1.into();
    fs::write(&path, serde_json::to_vec(&loaded).unwrap()).unwrap();
    let mut settings = root.settings();
    let stale = settings.view().revision;
    let mut winner = loaded.clone();
    winner["futureA"] = serde_json::json!({"changed": true});
    winner.as_object_mut().unwrap().remove("futureB");
    winner["general"].as_object_mut().unwrap().remove("futureG");
    winner["general"]["launcher"] = false.into();
    fs::write(&path, serde_json::to_vec(&winner).unwrap()).unwrap();
    assert!(matches!(
        settings.update(SettingsPatch::Updates(false), &stale),
        Err(SaveError::Conflict(_))
    ));
    settings.retry().unwrap();
    let saved: serde_json::Value = serde_json::from_slice(&fs::read(&path).unwrap()).unwrap();
    assert_eq!(saved["futureA"], serde_json::json!({"changed": true}));
    assert!(saved.get("futureB").is_none());
    assert!(saved["general"].get("futureG").is_none());
    assert_eq!(saved["general"]["updates"], false);
    assert_eq!(saved["general"]["launcher"], false);
}
