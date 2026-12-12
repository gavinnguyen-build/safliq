//! On-chain premium pricing.
//!
//! The price of one unit of cover (pays $1 if the strike is touched) is the
//! probability that SOL touches the strike before expiry, plus a margin for
//! the LP vault:
//!
//! ```text
//! touch   = 2 * (1 - Φ(|ln(K/S)| / (σ_daily * sqrt(days))))   reflection principle
//! price   = touch * 1.25 + 0.4% + utilisation * 2%            clamped to [0.5%, 95%]
//! ```
//!
//! Everything is plain f64 arithmetic with hand-written `ln`, `exp` and
//! `sqrt`, so the program does not depend on libm being available on SBF.

const LN2: f64 = core::f64::consts::LN_2;

const MARKUP: f64 = 1.25;
const BASE_SPREAD: f64 = 0.004;
const UTIL_SPREAD: f64 = 0.02;
const MIN_PRICE: f64 = 0.005;
const MAX_PRICE: f64 = 0.95;

/// Price of one unit of cover, in parts per million of the coverage.
pub fn yes_price_ppm(spot: u64, strike: u64, duration_secs: i64, sigma_bps: u16, util_bps: u64) -> u64 {
    let p = yes_price(
        spot as f64,
        strike as f64,
        duration_secs as f64 / 86_400.0,
        sigma_bps as f64 / 10_000.0,
        util_bps as f64 / 10_000.0,
    );
    (p * 1_000_000.0) as u64
}

pub fn yes_price(spot: f64, strike: f64, days: f64, sigma_daily: f64, util: f64) -> f64 {
    let dist = abs(ln(strike / spot));
    let sigma = sigma_daily * sqrt(days);
    let touch = if sigma <= 0.0 { 0.0 } else { 2.0 * (1.0 - norm_cdf(dist / sigma)) };
    clamp(touch * MARKUP + BASE_SPREAD + util * UTIL_SPREAD, MIN_PRICE, MAX_PRICE)
}

/// Standard normal CDF, Abramowitz & Stegun 26.2.17 (|error| < 7.5e-8).
pub fn norm_cdf(x: f64) -> f64 {
    let k = 1.0 / (1.0 + 0.231_641_9 * abs(x));
    let d = 0.398_942_3 * exp(-x * x / 2.0);
    let p = d * k * (0.319_381_5 + k * (-0.356_563_8 + k * (1.781_478 + k * (-1.821_256 + k * 1.330_274))));
    if x > 0.0 { 1.0 - p } else { p }
}

fn abs(x: f64) -> f64 {
    if x < 0.0 { -x } else { x }
}

fn clamp(x: f64, lo: f64, hi: f64) -> f64 {
    if x < lo { lo } else if x > hi { hi } else { x }
}

/// Square root by Newton's method.
pub fn sqrt(x: f64) -> f64 {
    if x <= 0.0 {
        return 0.0;
    }
    let mut g = if x > 1.0 { x / 2.0 } else { 1.0 };
    for _ in 0..60 {
        let next = 0.5 * (g + x / g);
        if abs(next - g) <= 1e-15 * next {
            return next;
        }
        g = next;
    }
    g
}

/// Natural log: reduce x to m * 2^k with m in [0.75, 1.5), then
/// ln(m) = 2 * atanh((m - 1) / (m + 1)) by its power series.
pub fn ln(x: f64) -> f64 {
    if x <= 0.0 {
        return f64::NEG_INFINITY;
    }
    let mut m = x;
    let mut k = 0i32;
    while m >= 1.5 {
        m /= 2.0;
        k += 1;
    }
    while m < 0.75 {
        m *= 2.0;
        k -= 1;
    }
    let z = (m - 1.0) / (m + 1.0);
    let z2 = z * z;
    let mut term = z;
    let mut sum = 0.0;
    let mut n = 1.0;
    while n < 60.0 {
        sum += term / n;
        term *= z2;
        n += 2.0;
    }
    2.0 * sum + (k as f64) * LN2
}

/// e^x: reduce x = k*ln2 + r with |r| <= ln2/2, then Taylor series for e^r.
pub fn exp(x: f64) -> f64 {
    if x < -700.0 {
        return 0.0;
    }
    if x > 700.0 {
        return f64::INFINITY;
    }
    let k = round(x / LN2);
    let r = x - k * LN2;
    let mut term = 1.0;
    let mut sum = 1.0;
    let mut n = 1.0;
    while n < 30.0 {
        term *= r / n;
        sum += term;
        n += 1.0;
    }
    let mut result = sum;
    let mut i = k as i32;
    while i > 0 {
        result *= 2.0;
        i -= 1;
    }
    while i < 0 {
        result /= 2.0;
        i += 1;
    }
    result
}

fn round(x: f64) -> f64 {
    let t = x as i64 as f64;
    if x - t >= 0.5 {
        t + 1.0
    } else if t - x >= 0.5 {
        t - 1.0
    } else {
        t
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn close(a: f64, b: f64, tol: f64) -> bool {
        (a - b).abs() <= tol
    }

    #[test]
    fn math_helpers_match_std() {
        for &x in &[0.01, 0.3, 0.5, 0.91, 1.0, 1.09, 2.0, 7.5, 1234.5] {
            assert!(close(ln(x), x.ln(), 1e-12), "ln({x})");
            assert!(close(sqrt(x), x.sqrt(), 1e-12), "sqrt({x})");
        }
        for &x in &[-20.0, -3.2, -0.5, 0.0, 0.7, 4.0] {
            assert!(close(exp(x), x.exp(), 1e-12 * x.exp().max(1.0)), "exp({x})");
        }
        assert!(close(norm_cdf(0.0), 0.5, 1e-6));
        assert!(close(norm_cdf(1.96), 0.975, 1e-4));
        assert!(close(norm_cdf(-1.96), 0.025, 1e-4));
    }

    #[test]
    fn premium_behaves_sensibly() {
        // Long 10x at $200, liq ~$182, 24h, 4.5% daily vol, empty vault.
        let p = yes_price(200.0, 182.0, 1.0, 0.045, 0.0);
        assert!(p > 0.03 && p < 0.08, "24h 9% away: {p}");
        // Closer strike costs more, longer duration costs more.
        assert!(yes_price(200.0, 190.0, 1.0, 0.045, 0.0) > p);
        assert!(yes_price(200.0, 182.0, 7.0, 0.045, 0.0) > p);
        // Busier vault costs more.
        assert!(yes_price(200.0, 182.0, 1.0, 0.045, 0.3) > p);
        // Symmetric in log distance for shorts.
        let up = yes_price(200.0, 200.0 * 200.0 / 182.0, 1.0, 0.045, 0.0);
        assert!(close(up, p, 1e-9));
        // Clamped.
        assert_eq!(yes_price(200.0, 199.99, 7.0, 0.5, 1.0), MAX_PRICE);
        assert_eq!(yes_price(200.0, 100.0, 1.0 / 24.0, 0.045, 0.0), MIN_PRICE);
    }

    #[test]
    fn ppm_conversion() {
        let ppm = yes_price_ppm(200_000_000, 182_000_000, 86_400, 450, 0);
        let f = yes_price(200.0, 182.0, 1.0, 0.045, 0.0);
        assert!((ppm as f64 - f * 1e6).abs() <= 1.0);
    }
}
