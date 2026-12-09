use jiff::Timestamp;

pub fn now_ms() -> f64 {
    nsh_core::time::unix_ms()
}

pub fn instant(ms: f64) -> Timestamp {
    Timestamp::from_millisecond(ms as i64).unwrap_or(Timestamp::UNIX_EPOCH)
}

pub fn parse(text: &str) -> Option<Timestamp> {
    text.parse().ok()
}

pub fn parse_ms(text: &str) -> Option<f64> {
    parse(text).map(|at| at.as_millisecond() as f64)
}

pub fn hourly(times: impl IntoIterator<Item = f64>, now: f64, hours: usize) -> Vec<u32> {
    let mut counts = vec![0; hours];
    for at in times {
        let back = ((now - at) / 3_600_000.0).floor();
        if back >= 0.0 && (back as usize) < hours {
            counts[hours - 1 - back as usize] += 1;
        }
    }
    counts
}
