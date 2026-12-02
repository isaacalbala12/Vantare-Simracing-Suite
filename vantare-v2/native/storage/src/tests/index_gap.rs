//! #2949, #3010 · Un bloque nuevo solo se confirma si `lost_before` declara
//! exactamente los bloques que faltan (ninguno si es consecutivo).

use super::*;

/// Bloque `index` con `lost` bloques descartados declarados justo antes.
fn declaring(index: u64, lost: u64) -> SeriesChunk {
    let mut value = chunk(index, usize::try_from(index - 1).unwrap());
    value.lost_before = lost;
    value
}

fn rejected(store: &mut Store, value: &SeriesChunk) {
    let watermark = store.watermark;
    let error = store.append(value, None).unwrap_err();
    assert_eq!(
        error.downcast_ref::<IncoherentGap>(),
        Some(&IncoherentGap {
            watermark,
            index: value.index,
            lost_before: value.lost_before,
        })
    );
    assert_eq!(store.watermark, watermark);
    assert!(!store.failed, "rechazar no deja la escritura incierta");
}

fn stored(store: &Store) -> Vec<u64> {
    store
        .page(0, MAX_PAGE_CHUNKS)
        .unwrap()
        .iter()
        .map(|value| value.index)
        .collect()
}

#[test]
fn a_jump_that_does_not_declare_exactly_the_missing_blocks_is_never_stored() {
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    // Primer bloque: lo que falta antes de él también se declara.
    rejected(&mut store, &declaring(3, 0));
    rejected(&mut store, &declaring(3, 1));
    assert_eq!(store.append(&declaring(1, 0), None).unwrap(), 1);
    // Sin declarar, de menos y de más.
    for lost in [0, 1, 3] {
        rejected(&mut store, &declaring(4, lost));
    }
    assert_eq!(stored(&store), [1]);
    assert_eq!(store.append(&declaring(4, 2), None).unwrap(), 4);
    assert_eq!(stored(&store), [1, 4]);
}

#[test]
fn declared_jumps_and_identical_retries_survive_a_resume() {
    let db = Database::new();
    let first = declaring(3, 2);
    let second = declaring(6, 2);
    {
        let mut store = Store::open(&db.0, false).unwrap();
        assert_eq!(store.append(&first, None).unwrap(), 3);
        assert_eq!(store.append(&second, None).unwrap(), 6);
    }
    let mut store = Store::open(&db.0, false).unwrap();
    // Reemplazo idempotente de lo ya escrito, con salto incluido.
    assert_eq!(store.append(&first, None).unwrap(), 6);
    assert_eq!(store.append(&second, None).unwrap(), 6);
    rejected(&mut store, &declaring(8, 0));
    assert_eq!(store.append(&declaring(7, 0), None).unwrap(), 7);
    assert_eq!(stored(&store), [3, 6, 7]);
}

#[test]
fn a_consecutive_block_that_declares_a_loss_is_never_stored() {
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    // También como primer bloque: antes del 1 no falta nada.
    rejected(&mut store, &declaring(1, 1));
    assert_eq!(store.append(&declaring(1, 0), None).unwrap(), 1);
    rejected(&mut store, &declaring(2, 1));
    assert_eq!(stored(&store), [1]);
    assert_eq!(store.append(&declaring(2, 0), None).unwrap(), 2);
}
