//! Acceso del host de overlays: política del núcleo, sin firma/red propia.
use crate::Kind;
use gpui::{App, Global};
use vantare_ipc::control::{Feed, Policy};

struct Access(Feed);
impl Global for Access {}
pub(crate) fn allowed(kind: Kind, policy: &Policy) -> bool {
    vantare_ipc::control::wall_ms().is_ok_and(|now_ms| allowed_at(kind, policy, now_ms))
}
fn allowed_at(kind: Kind, policy: &Policy, now_ms: u64) -> bool {
    policy.current_at(now_ms)
        && policy.state.permits_access()
        && policy.catalog.allows_full_widget(kind.name())
}
pub(crate) fn denied(kind: Kind, cx: &App) -> bool {
    // Workshop/paridad no instalan este global: son previsualizaciones locales.
    cx.try_global::<Access>()
        .is_some_and(|access| !allowed(kind, &access.0.policy()))
}
fn message(policy: &Policy) -> String {
    if let Some(message) = vantare_services::outcome::policy_message(policy) {
        message
    } else if policy.current() && policy.state.permits_access() {
        "Incluida en Pro".into()
    } else {
        "Inicia sesión en Vantare para ver tus overlays".into()
    }
}
pub(crate) fn notice(cx: &App) -> String {
    cx.try_global::<Access>().map_or_else(
        || "Inicia sesión en Vantare para ver tus overlays".into(),
        |access| message(&access.0.policy()),
    )
}
pub(crate) fn install(feed: Option<Feed>, cx: &mut App) {
    let Some(feed) = feed else { return };
    cx.set_global(Access(feed));
    cx.spawn(async move |cx| {
        let mut previous = (
            false,
            vantare_ipc::control::CatalogAccess::Free,
            vantare_ipc::control::AccessState::NoCredential,
        );
        loop {
            cx.background_executor()
                .timer(std::time::Duration::from_millis(250))
                .await;
            cx.update(|cx| {
                let policy = cx.global::<Access>().0.policy();
                let allowed = policy.current() && policy.state.permits_access();
                let current = (allowed, policy.catalog, policy.state);
                if current != previous {
                    previous = current;
                    cx.refresh_windows();
                }
            });
        }
    })
    .detach();
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn clock_behind_overlay_notice_contains_the_local_date_and_time() {
        let policy = Policy::denied(vantare_ipc::control::AccessState::ClockBehind {
            until_ms: 1_900_000_000_000,
        });
        let text = message(&policy);
        assert!(text.contains("hora local") && text.contains("/2030"));
        assert!(!text.contains("fecha indicada"));
        assert_ne!(
            text,
            message(&Policy::denied(
                vantare_ipc::control::AccessState::ClockBehind {
                    until_ms: 1_900_086_400_000
                }
            ))
        );
    }
    #[test]
    fn every_overlay_reads_the_explicit_state_without_display_error_inference() {
        use vantare_ipc::control::{AccessState, CatalogAccess, VERSION};
        let base = Policy {
            version: VERSION,
            revision: 1,
            checked_at_ms: 1000,
            catalog: CatalogAccess::Pro,
            error: Some("ignored diagnostic".into()),
            ..Policy::default()
        };
        for state in [
            AccessState::Active,
            AccessState::Grace,
            AccessState::NoCredential,
            AccessState::Unconfigured,
            AccessState::Expired,
            AccessState::RecoveryRequired,
            AccessState::ClockBehind { until_ms: u64::MAX },
            AccessState::Revoked,
            AccessState::Unavailable,
            AccessState::UpdateRequired,
        ] {
            let policy = Policy {
                state,
                ..base.clone()
            };
            for &kind in Kind::ALL {
                assert_eq!(
                    allowed_at(kind, &policy, 1000),
                    state.permits_access(),
                    "{state:?}/{kind:?}"
                );
            }
            if let Some(expected) = vantare_services::outcome::policy_message(&policy) {
                assert_eq!(message(&policy), expected);
            }
        }
    }

    #[test]
    fn catalog_contract_matches_registered_product_names() {
        use std::collections::BTreeSet;
        use vantare_ipc::control::CatalogAccess;

        // Identificadores del contrato comercial, independientes del registro.
        // Un rename, una baja o un alta accidental deben exigir revisión explícita.
        for (catalog, expected) in [
            (
                CatalogAccess::Free,
                vec!["delta", "pedals", "relative", "standings"],
            ),
            (
                CatalogAccess::LaunchV1,
                vec!["delta", "pedals", "relative", "standings"],
            ),
        ] {
            let actual: BTreeSet<_> = Kind::ALL
                .iter()
                .filter(|kind| catalog.allows_full_widget(kind.name()))
                .map(|kind| kind.name())
                .collect();
            assert_eq!(actual, expected.into_iter().collect(), "{catalog:?}");
        }
        let names: BTreeSet<_> = Kind::ALL.iter().map(|kind| kind.name()).collect();
        assert_eq!(names.len(), Kind::ALL.len(), "nombres únicos del registro");
        for &kind in Kind::ALL {
            assert!(CatalogAccess::Pro.allows_widget(kind.name()), "{kind:?}");
            assert_eq!(kind.name().parse::<Kind>(), Ok(kind));
        }
    }
    #[test]
    fn free_launch_and_pro_apply_to_every_product_widget() {
        use vantare_ipc::control::CatalogAccess;
        for catalog in [
            CatalogAccess::Free,
            CatalogAccess::LaunchV1,
            CatalogAccess::Pro,
        ] {
            let policy = Policy {
                version: vantare_ipc::control::VERSION,
                revision: 1,
                checked_at_ms: vantare_ipc::control::wall_ms().expect("wall"),
                state: vantare_ipc::control::AccessState::Active,
                catalog,
                ..Policy::default()
            };
            for &kind in Kind::ALL {
                let expected = match catalog {
                    CatalogAccess::Free => matches!(
                        kind,
                        Kind::Standings | Kind::Pedals | Kind::Relative | Kind::Delta
                    ),
                    CatalogAccess::LaunchV1 => matches!(
                        kind,
                        Kind::Standings | Kind::Pedals | Kind::Relative | Kind::Delta
                    ),
                    CatalogAccess::Pro | CatalogAccess::Founders => true,
                };
                assert_eq!(allowed(kind, &policy), expected, "{catalog:?} {kind:?}");
            }
            assert_eq!(message(&policy), "Incluida en Pro");
        }
    }
    #[test]
    fn protocol_mismatch_has_an_actionable_notice_and_never_prints_peer_text() {
        assert_eq!(
            message(&Policy {
                state: vantare_ipc::control::AccessState::UpdateRequired,
                ..Policy::default()
            }),
            vantare_ipc::control::VERSION_ERROR
        );
        assert_eq!(
            message(&Policy {
                error: Some("texto arbitrario del peer".into()),
                ..Policy::default()
            }),
            message(&Policy::default())
        );
    }
    #[test]
    fn every_overlay_requires_a_valid_session_and_its_catalog_access() {
        let mut policy = Policy::default();
        for &kind in Kind::ALL {
            assert!(!allowed(kind, &policy));
        }
        policy.version = vantare_ipc::control::VERSION;
        policy.revision = 1;
        policy.checked_at_ms = vantare_ipc::control::wall_ms().expect("wall");
        policy.state = vantare_ipc::control::AccessState::Active;
        policy.catalog = vantare_ipc::control::CatalogAccess::Pro;
        for &kind in Kind::ALL {
            assert!(allowed(kind, &policy));
        }
        for denied in [
            Policy {
                signed_until_ms: Some(policy.checked_at_ms),
                ..policy.clone()
            },
            Policy {
                checked_at_ms: policy.checked_at_ms - 2001,
                ..policy.clone()
            },
            Policy {
                state: vantare_ipc::control::AccessState::Unavailable,
                ..policy.clone()
            },
            Policy {
                state: vantare_ipc::control::AccessState::NoCredential,
                ..policy.clone()
            },
            Policy {
                version: vantare_ipc::control::VERSION - 1,
                ..policy
            },
        ] {
            for &kind in Kind::ALL {
                assert!(!allowed(kind, &denied));
            }
        }
    }
}
