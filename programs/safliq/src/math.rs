//! Integer math shared with the Go (`backend/pricing`) and TypeScript code.
//! Vectors live in `vectors/cover.json` (CLAUDE.md invariant 2).

pub const PPM: u64 = 1_000_000;
pub const CURVE_POINTS: usize = 16;

/// A value curve is valid when v_0 = 0, v_15 = 1e6 and it never decreases
/// (SPEC 5.2).
pub fn curve_valid(curve: &[u32; CURVE_POINTS]) -> bool {
    if curve[0] != 0 || curve[CURVE_POINTS - 1] as u64 != PPM {
        return false;
    }
    curve.windows(2).all(|w| w[0] <= w[1])
}

/// v(P) in ppm by linear interpolation between p_j = entry * j / 15. Only
/// called for price < entry.
fn value_ppm(curve: &[u32; CURVE_POINTS], entry: u64, price: u64) -> Option<u64> {
    let n = (CURVE_POINTS - 1) as u128;
    let scaled = (price as u128).checked_mul(n)?; // 15 * price
    let j = (scaled / entry as u128) as usize; // floor(15 * price / entry) < 15
    if j >= CURVE_POINTS - 1 {
        return Some(PPM);
    }
    let vj = curve[j] as u128;
    let vn = curve[j + 1] as u128;
    let rem = scaled - (j as u128) * (entry as u128); // 15*price - j*entry
    let v = vj + (vn - vj).checked_mul(rem)? / entry as u128;
    u64::try_from(v).ok()
}

/// SPEC 5.2: payout = coverage * (1e6 - v(P)) / 1e6 for P < P0, else 0.
/// u128 intermediates, round down. `None` only on a malformed input.
pub fn proportional_payout(curve: &[u32; CURVE_POINTS], coverage: u64, entry: u64, price: u64) -> Option<u64> {
    if entry == 0 {
        return None;
    }
    if price >= entry {
        return Some(0);
    }
    let v = value_ppm(curve, entry, price)?.min(PPM);
    let p = (coverage as u128).checked_mul((PPM - v) as u128)? / PPM as u128;
    u64::try_from(p).ok()
}

/// SPEC 6A: a winning stake's share of the losing pool, floor(0.8 * L * s / W).
pub fn winner_share(losing: u64, stake: u64, winning: u64) -> Option<u64> {
    if winning == 0 {
        return None;
    }
    let v = (losing as u128).checked_mul(8)?.checked_mul(stake as u128)? / ((winning as u128).checked_mul(10)?);
    u64::try_from(v).ok()
}

/// The part of the losing pool moved to the vault at settlement: floor(0.2 L).
/// The rounding dust of the winner shares follows with the last claim.
pub fn rake_at_settle(losing: u64) -> u64 {
    ((losing as u128) * 2 / 10) as u64
}

pub fn mul_div(a: u64, b: u64, c: u64) -> Option<u64> {
    if c == 0 {
        return None;
    }
    u64::try_from((a as u128) * (b as u128) / (c as u128)).ok()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn vectors() -> serde_like::Doc {
        serde_like::parse(include_str!("../../../vectors/cover.json"))
    }

    #[test]
    fn payout_vectors() {
        let d = vectors();
        assert!(curve_valid(&d.curve));
        for (price, want) in &d.cases {
            assert_eq!(proportional_payout(&d.curve, d.coverage, d.entry, *price), Some(*want), "price {price}");
        }
        assert_eq!(proportional_payout(&d.curve, d.c1_coverage, d.entry, d.c1_price), Some(d.c1_payout));
    }

    #[test]
    fn predict_split_vector() {
        let d = vectors();
        let mut paid = 0;
        for (i, s) in d.winning.iter().enumerate() {
            let pay = s + winner_share(d.losing, *s, d.winning.iter().sum()).unwrap();
            assert_eq!(pay, d.pays[i]);
            paid += pay - s;
        }
        assert_eq!(d.losing - paid, d.rake);
    }

    #[test]
    fn curve_checks() {
        let mut c = [0u32; 16];
        for (j, v) in c.iter_mut().enumerate() {
            *v = (j as u64 * PPM / 15) as u32;
        }
        assert!(curve_valid(&c));
        c[3] = c[2] - 1;
        assert!(!curve_valid(&c));
        c[3] = c[2];
        c[15] = 999_999;
        assert!(!curve_valid(&c));
    }

    /// Tiny reader for the shared vector file (no serde in the program).
    mod serde_like {
        pub struct Doc {
            pub curve: [u32; 16],
            pub coverage: u64,
            pub entry: u64,
            pub cases: Vec<(u64, u64)>,
            pub c1_coverage: u64,
            pub c1_price: u64,
            pub c1_payout: u64,
            pub losing: u64,
            pub winning: Vec<u64>,
            pub pays: Vec<u64>,
            pub rake: u64,
        }
        fn nums(s: &str) -> Vec<u64> {
            s.split(|c: char| !c.is_ascii_digit()).filter(|x| !x.is_empty()).map(|x| x.parse().unwrap()).collect()
        }
        fn after<'a>(s: &'a str, key: &str) -> &'a str {
            &s[s.find(key).unwrap_or_else(|| panic!("{key}")) + key.len()..]
        }
        fn upto<'a>(s: &'a str, end: char) -> &'a str {
            &s[..s.find(end).unwrap()]
        }
        pub fn parse(s: &str) -> Doc {
            let curve: Vec<u64> = nums(upto(after(s, "\"curve\":"), ']'));
            let mut c = [0u32; 16];
            for (i, v) in curve.iter().enumerate() {
                c[i] = *v as u32;
            }
            let cov = nums(upto(after(s, "\"coverage\":"), ','))[0];
            let entry = nums(upto(after(s, "\"entry\":"), ','))[0];
            let cases_s = upto(after(s, "\"cases\":"), ']');
            let cn = nums(cases_s);
            let cases = cn.chunks(2).map(|x| (x[0], x[1])).collect();
            let c1 = upto(after(s, "\"c1pct\":"), '}');
            let c1n = nums(c1);
            let ps = after(s, "\"predict_split\":");
            let losing = nums(upto(after(ps, "\"losing\":"), ','))[0];
            let winning = nums(upto(after(ps, "\"winning\":"), ']'));
            let pays = nums(upto(after(ps, "\"winner_payouts\":"), ']'));
            let rake = nums(upto(after(ps, "\"rake\":"), '}'))[0];
            Doc { curve: c, coverage: cov, entry, cases, c1_coverage: c1n[0], c1_price: c1n[1], c1_payout: c1n[2], losing, winning, pays, rake }
        }
    }
}
