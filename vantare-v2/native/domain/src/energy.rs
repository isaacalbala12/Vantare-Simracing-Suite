//! Qué clases de LMU gastan energía virtual. La lista es la del núcleo.

const LIST: &str = include_str!("../../../core-go/internal/domain/energia-virtual.txt");

/// `None` si la clase no se conoce o mezcla las que sí y las que no.
#[must_use]
pub fn uses_virtual_energy(class: &str) -> Option<bool> {
    let mut found = class
        .split(|c: char| !c.is_alphanumeric())
        .filter_map(|word| {
            LIST.lines().find_map(|line| {
                let (name, uses) = line.split_once(' ')?;
                (name.eq_ignore_ascii_case(word)).then_some(uses.trim() == "si")
            })
        });
    let first = found.next()?;
    found.all(|uses| uses == first).then_some(first)
}

#[cfg(test)]
mod tests {
    use super::uses_virtual_energy;

    /// Los mismos casos que `TestVirtualEnergy` del núcleo.
    #[test]
    fn follows_the_list_of_the_core() {
        for class in [
            "Hyper",
            "WEC Hypercar 2026",
            "lmdh",
            "GT3",
            "LMGT3 Class",
            "GT3_ELMS",
        ] {
            assert_eq!(uses_virtual_energy(class), Some(true), "{class}");
        }
        for class in ["LMP2", "LMP2_ELMS", "LMP3", "LM GTE"] {
            assert_eq!(uses_virtual_energy(class), Some(false), "{class}");
        }
        for class in [
            "",
            "Class-001",
            "SuperHyperGT",
            "GT4",
            "Hypercar & LMP2",
            "#",
            "Clases",
        ] {
            assert_eq!(uses_virtual_energy(class), None, "{class}");
        }
    }
}
