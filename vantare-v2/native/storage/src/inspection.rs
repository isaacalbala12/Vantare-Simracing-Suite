//! Lecturas para Hub: cálculo canónico en storage, sin enlazar runtime/DuckDB en UI.
use serde_json::{Value, json};
use vantare_runtime::flows::{ANALYSIS_VERSION, LapSummary, SignalSummary};

#[cfg(test)]
use super::MAX_PAGE_CHUNKS;
use super::{Result, SeriesAnalysis, SeriesChunk, Store, lap_cache, scan_windows};

pub(super) fn open_error(error: &(dyn std::error::Error + Send + Sync + 'static)) -> Value {
    // DuckDB no expone un código específico de lock; conserva su diagnóstico.
    let detail = error.to_string();
    let lower = detail.to_lowercase();
    let code = if error
        .downcast_ref::<std::io::Error>()
        .is_some_and(|e| e.kind() == std::io::ErrorKind::NotFound)
    {
        "missing"
    } else if lower.contains("could not set lock")
        || lower.contains("conflicting lock")
        || lower.contains("file is already open in")
        || lower.contains("being used by another process")
    {
        "locked"
    } else if lower.contains("versión") || lower.contains("series_meta") {
        "incompatible"
    } else {
        "unreadable"
    };
    json!(["error", code, detail])
}

fn signal(summary: SignalSummary) -> Value {
    json!({"reliable": summary.reliable, "estimated": summary.estimated,
        "stale": summary.stale, "unavailable": summary.unavailable,
        "mean": summary.mean, "min": summary.min, "max": summary.max})
}

pub(super) fn lap(summary: &LapSummary) -> Value {
    json!({"epoch": summary.id.epoch, "session": summary.id.session.0,
        "car": summary.id.car.0, "lap": summary.id.lap,
        "first_chunk": summary.first_chunk, "sealed": summary.sealed_at.is_some(),
        "gap": summary.gap, "samples": summary.samples,
        "observed_span_s": summary.continuous_span_s(),
        "first_elapsed_s": summary.first_elapsed_s,
        "last_elapsed_s": summary.last_elapsed_s,
        "speed": signal(summary.speed_mps), "throttle": signal(summary.throttle),
        "brake": signal(summary.brake)})
}

pub(super) fn summaries(store: &Store) -> Result<Value> {
    match lap_cache::summaries(store) {
        Ok(Some(summary)) => return Ok(summary),
        Ok(None) => {}
        Err(error) => {
            use std::io::Write;
            let _written = writeln!(std::io::stderr(), "releer resumen de vueltas: {error}");
        }
    }
    summaries_by_windows(store)
}

pub(super) fn summaries_by_windows(store: &Store) -> Result<Value> {
    let mut summary = Summary::new()?;
    scan_windows(&store.connection, store.watermark, |chunks| {
        summary.consume(chunks)
    })?;
    Ok(summary.finish(store))
}

#[cfg(test)]
pub(super) fn summaries_by_pages(store: &Store) -> Result<Value> {
    let mut summary = Summary::new()?;
    let mut after = 0;
    loop {
        let chunks = store.page(after, MAX_PAGE_CHUNKS)?;
        let Some(last) = chunks.last() else {
            return Ok(summary.finish(store));
        };
        summary.consume(&chunks)?;
        after = last.index;
    }
}

pub(super) const CLOSED_LAPS: usize = 255;

struct Summary {
    analysis: SeriesAnalysis,
    total: u64,
    lost: u64,
    previous: u64,
}

impl Summary {
    fn new() -> Result<Self> {
        Ok(Self {
            // Una activa + 255 recientes.
            analysis: SeriesAnalysis::new(CLOSED_LAPS)?,
            total: 0,
            lost: 0,
            previous: 0,
        })
    }

    fn consume(&mut self, chunks: &[SeriesChunk]) -> Result<()> {
        for chunk in chunks {
            lap_cache::check_loss(self.previous, chunk)?;
            self.previous = chunk.index;
            // La cola final descartada se calcula fuera de aquí: attempted − watermark.
            self.lost = self.lost.saturating_add(chunk.lost_before);
            self.analysis.consume(chunk)?;
            #[cfg(test)]
            super::tests::consumed(chunk.index);
            if self
                .analysis
                .find_lap((&chunk.block).into())
                .is_some_and(|summary| summary.first_chunk == chunk.index)
            {
                self.total += 1;
            }
        }
        Ok(())
    }

    fn finish(self, store: &Store) -> Value {
        let Self {
            analysis,
            total,
            lost,
            ..
        } = self;
        let mut laps: Vec<_> = analysis.recent().iter().collect();
        laps.extend(analysis.active());
        laps.sort_by_key(|summary| summary.first_chunk);
        summary_frame(store, total, lost, laps.into_iter().map(lap).collect())
    }
}

/// Rellena `next_chunk`; `after` es el de la última.
pub(super) fn link(laps: &mut [Value], after: Option<u64>) {
    let mut next = json!(after);
    for lap in laps.iter_mut().rev() {
        lap["next_chunk"] = next;
        next = lap["first_chunk"].clone();
    }
}

pub(super) fn summary_frame(store: &Store, total: u64, lost: u64, mut laps: Vec<Value>) -> Value {
    link(&mut laps, None);
    // #2916: el motivo anotado, o null si no hay (nada perdido o base anterior).
    let cause = store.cause.map(vantare_runtime::flows::LossCause::name);
    json!(["summaries", ANALYSIS_VERSION, total, laps, lost, cause])
}

pub(super) fn page(store: &Store, after: u64, limit: usize) -> Result<Value> {
    use vantare_runtime::flows::LapSample;
    fn reliable(value: vantare_domain::Quality<f64>) -> Option<f64> {
        match value {
            vantare_domain::Quality::Reliable(value) => Some(value),
            _ => None,
        }
    }
    fn sample(sample: &LapSample) -> Value {
        // Solo Reliable se dibuja; null significa ausencia/calidad no fiable, nunca cero.
        json!({"distance": reliable(sample.distance_m), "elapsed": reliable(sample.elapsed_s),
            "speed": reliable(sample.speed_mps), "throttle": reliable(sample.throttle),
            "brake": reliable(sample.brake)})
    }
    let chunks = store.page(after, limit)?;
    if !chunks.is_empty() {
        let mut previous: u64 = store.connection.query_row(
            "SELECT coalesce(max(idx), 0)::UBIGINT FROM series_chunks WHERE idx <= ?",
            [after],
            |row| row.get(0),
        )?;
        for chunk in &chunks {
            lap_cache::check_loss(previous, chunk)?;
            previous = chunk.index;
        }
    }
    let values: Vec<_> = chunks
        .iter()
        .map(|chunk| {
            json!({
                "index": chunk.index, "offset": chunk.offset,
                "epoch": chunk.block.epoch, "session": chunk.block.session.0,
                "car": chunk.block.car.0, "lap": chunk.block.lap,
                "gap": chunk.block.gap || chunk.lost_before > 0,
                "samples": chunk.block.samples.iter().map(sample).collect::<Vec<_>>()
            })
        })
        .collect();
    Ok(json!(["plot-page", "series-plot.v1", values]))
}
