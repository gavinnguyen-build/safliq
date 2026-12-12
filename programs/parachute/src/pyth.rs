//! Minimal reader for Pyth `PriceUpdateV2` accounts (owned by the Pyth
//! receiver program), so settlement can use Pyth's own on-chain price instead
//! of a price pushed by the keeper.
//!
//! Layout: 8 discriminator | 32 write authority | verification level
//! (0 = Partial { u8 }, 1 = Full) | 32 feed id | i64 price | u64 conf
//! | i32 exponent | i64 publish time | ...

use anchor_lang::prelude::*;

/// The Pyth Solana receiver program that owns every PriceUpdateV2 account.
pub const RECEIVER_PROGRAM: Pubkey = pubkey!("rec5EKMGg6MxZYaMdyBfgwp4d5rB9T1VQH5pJv5LtFJ");

/// Pyth SOL/USD feed id.
pub const SOL_USD_FEED_ID: [u8; 32] = [
    0xef, 0x0d, 0x8b, 0x6f, 0xda, 0x2c, 0xeb, 0xa4, 0x1d, 0xa1, 0x5d, 0x40, 0x95, 0xd1, 0xda, 0x39,
    0x2a, 0x0d, 0x2f, 0x8e, 0xd0, 0xc6, 0xc7, 0xbc, 0x0f, 0x4c, 0xfa, 0xc8, 0xc2, 0x80, 0xb5, 0x6d,
];

/// sha256("account:PriceUpdateV2")[..8]; checked against the live devnet SOL/USD account.
pub const PRICE_UPDATE_V2_DISCRIMINATOR: [u8; 8] = [34, 241, 35, 99, 157, 126, 244, 205];

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct PythPrice {
    /// Price with 6 decimals.
    pub price: u64,
    /// Confidence interval with 6 decimals.
    pub conf: u64,
    pub publish_time: i64,
}

#[derive(Debug, PartialEq, Eq)]
pub enum PythError {
    TooShort,
    WrongDiscriminator,
    NotFullyVerified,
    WrongFeed,
    NonPositive,
}

/// Parses a PriceUpdateV2 account body. The caller must check the owner.
pub fn parse_price_update(data: &[u8]) -> core::result::Result<PythPrice, PythError> {
    if data.len() < 8 + 32 + 1 {
        return Err(PythError::TooShort);
    }
    if data[..8] != PRICE_UPDATE_V2_DISCRIMINATOR {
        return Err(PythError::WrongDiscriminator);
    }
    let mut o = 8 + 32;
    match data[o] {
        1 => o += 1, // Full
        _ => return Err(PythError::NotFullyVerified),
    }
    if data.len() < o + 32 + 8 + 8 + 4 + 8 {
        return Err(PythError::TooShort);
    }
    if data[o..o + 32] != SOL_USD_FEED_ID {
        return Err(PythError::WrongFeed);
    }
    o += 32;
    let raw = i64::from_le_bytes(data[o..o + 8].try_into().unwrap());
    o += 8;
    let conf = u64::from_le_bytes(data[o..o + 8].try_into().unwrap());
    o += 8;
    let expo = i32::from_le_bytes(data[o..o + 4].try_into().unwrap());
    o += 4;
    let publish_time = i64::from_le_bytes(data[o..o + 8].try_into().unwrap());
    if raw <= 0 {
        return Err(PythError::NonPositive);
    }
    Ok(PythPrice { price: rescale(raw as u64, expo), conf: rescale(conf, expo), publish_time })
}

/// Converts value * 10^expo to 6 decimals.
fn rescale(value: u64, expo: i32) -> u64 {
    let shift = expo + 6;
    let v = value as u128;
    let out = if shift >= 0 {
        v.saturating_mul(10u128.saturating_pow(shift as u32))
    } else {
        v / 10u128.pow((-shift) as u32)
    };
    out.min(u64::MAX as u128) as u64
}

#[cfg(test)]
mod tests {
    use super::*;
    pub fn encode(price: i64, conf: u64, expo: i32, publish_time: i64, full: bool, feed: [u8; 32]) -> Vec<u8> {
        let mut d = PRICE_UPDATE_V2_DISCRIMINATOR.to_vec();
        d.extend_from_slice(&[0u8; 32]);
        if full { d.push(1) } else { d.extend_from_slice(&[0, 5]) }
        d.extend_from_slice(&feed);
        d.extend_from_slice(&price.to_le_bytes());
        d.extend_from_slice(&conf.to_le_bytes());
        d.extend_from_slice(&expo.to_le_bytes());
        d.extend_from_slice(&publish_time.to_le_bytes());
        d.extend_from_slice(&[0u8; 32]);
        d
    }

    #[test]
    fn parses_and_rescales() {
        let d = encode(6_025_650_000, 1_360_000, -8, 1_700_000_000, true, SOL_USD_FEED_ID);
        let p = parse_price_update(&d).unwrap();
        assert_eq!(p.price, 60_256_500);
        assert_eq!(p.conf, 13_600);
        assert_eq!(p.publish_time, 1_700_000_000);
    }

    #[test]
    fn rejects_bad_accounts() {
        assert_eq!(parse_price_update(&[0u8; 10]), Err(PythError::TooShort));
        let partial = encode(1, 1, -8, 0, false, SOL_USD_FEED_ID);
        assert_eq!(parse_price_update(&partial), Err(PythError::NotFullyVerified));
        let other = encode(1, 1, -8, 0, true, [7u8; 32]);
        assert_eq!(parse_price_update(&other), Err(PythError::WrongFeed));
        let neg = encode(-5, 1, -8, 0, true, SOL_USD_FEED_ID);
        assert_eq!(parse_price_update(&neg), Err(PythError::NonPositive));
        let mut wrong = encode(1, 1, -8, 0, true, SOL_USD_FEED_ID);
        wrong[0] ^= 1;
        assert_eq!(parse_price_update(&wrong), Err(PythError::WrongDiscriminator));
    }
}
