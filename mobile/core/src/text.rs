/// A compact relative time: now, 5m, 2h, 3d, 2w. `at` and `now` are Unix
/// seconds.
///
/// This is `forum.Ago` on the server, repeated here because it has to keep
/// up with the clock on the device. Keep the two saying the same thing.
#[uniffi::export]
pub fn ago(at: i64, now: i64) -> String {
    const MINUTE: i64 = 60;
    const HOUR: i64 = 60 * MINUTE;
    const DAY: i64 = 24 * HOUR;
    let d = now - at;
    if d < MINUTE {
        "now".into()
    } else if d < HOUR {
        format!("{}m", d / MINUTE)
    } else if d < DAY {
        format!("{}h", d / HOUR)
    } else if d < 14 * DAY {
        format!("{}d", d / DAY)
    } else {
        format!("{}w", d / (7 * DAY))
    }
}

#[cfg(test)]
mod tests {
    use super::ago;

    #[test]
    fn ago_matches_the_server() {
        let now = 1_800_000_000;
        for (back, want) in [
            (0, "now"),
            (59, "now"),
            (60, "1m"),
            (3599, "59m"),
            (3600, "1h"),
            (86_399, "23h"),
            (86_400, "1d"),
            (13 * 86_400, "13d"),
            (14 * 86_400, "2w"),
            (60 * 86_400, "8w"),
        ] {
            assert_eq!(ago(now - back, now), want, "{back}s ago");
        }
        // A clock that is behind the server's must not read as the future.
        assert_eq!(ago(now + 30, now), "now");
    }
}
