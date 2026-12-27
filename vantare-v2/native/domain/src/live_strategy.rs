//! Consejo «llego o no llego» que calcula el núcleo, listo para enseñarse. Un
//! número a cero no se enseña: o no se sabe o contradiría el consejo.

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Verdict {
    /// Aún no hay consejo: solo el motivo.
    #[default]
    None,
    Finish,
    Stop,
}

/// Elige la frase que acompaña al consejo o lo sustituye.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Reason {
    /// Sin frase propia, o de una versión posterior.
    #[default]
    Other,
    Fuel,
    Energy,
    NoWindow,
    /// Falta la energía virtual: solo se mira la gasolina.
    FuelOnly,
    FewLaps,
    Neutral,
    Rain,
    Confirming,
    /// Reloj a cero y el líder sin cruzar.
    Leader,
    Pits,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Confidence {
    #[default]
    Indicative,
    Probable,
    Sure,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Alert {
    #[default]
    None,
    Finish,
    Short,
    /// Boxes en dos vueltas.
    Soon,
    /// Boxes en esta vuelta.
    Now,
}

#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct LiveStrategy {
    pub verdict: Verdict,
    /// En espera: es el último afirmado, hace `age_s`.
    pub held: bool,
    pub reason: Reason,
    pub confidence: Confidence,
    pub alert: Alert,
    pub age_s: f64,
    /// Vueltas que sobran; negativo, las que faltan.
    pub margin_laps: f64,
    /// Por delante, contando la que está en curso.
    pub race_laps: u32,
    pub first_stop_lap: u32,
    /// Cero, sin ventana de parada.
    pub last_stop_lap: u32,
    pub stops: u32,
    pub fuel_add_l: f64,
    /// Fracción 0–1.
    pub energy_add: f64,
    /// Fracción que quita una parada.
    pub saving_per_lap: f64,
}
