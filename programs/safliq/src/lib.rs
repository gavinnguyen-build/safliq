//! Safliq: Predict + LP + Cover on Meteora DLMM (SPEC 8).
//!
//! - **Predict:** parimutuel 15-minute price-range rounds. Losing stakes go
//!   80% to the winners pro rata and 20% to the vault's rake balance.
//! - **Cover:** proportional cover on a DLMM position. At expiry the vault
//!   pays `coverage * (1e6 - v(P)) / 1e6`, where `coverage = c * V0` is fully
//!   locked at purchase and `v` is the quoter-signed 16-point value curve.
//! - **Vault:** underwriter capital (shares priced on NAV = balance minus the
//!   rake balance), premiums (90%) and the Predict rake.
//!
//! Pricing is off-chain (backend `pricing` package); the quoter co-signs every
//! cover. Prices are `u64` USD per whole token scaled by 1e12; money is tUSDC
//! with 6 decimals.

use anchor_lang::prelude::*;
use anchor_spl::associated_token::AssociatedToken;
use anchor_spl::token::{self, Burn, Mint, MintTo, Token, TokenAccount, Transfer};

pub mod math;

declare_id!("a7RDWmv8KM4GisHxPc24jpjnZKsneNLUoS9HKAj8gFs");

pub const USDC_DECIMALS: u8 = 6;
pub const USDC: u64 = 1_000_000;
pub const PRICE_SCALE: u64 = 1_000_000_000_000;
pub const FAUCET_MAX: u64 = 10_000 * USDC;

/// Meteora DLMM program (same id on mainnet and devnet).
pub const DLMM_PROGRAM: Pubkey = pubkey!("LBUZKhRxPF3XUpBCjp4YzTKgLccjZhTSDM9YuVaPwxo");
/// PositionV2 account discriminator and field offsets (SPEC 17, read from the
/// IDL of @meteora-ag/dlmm 1.9.14: bytemuck, lb_pair @8, owner @40).
pub const POSITION_V2_DISC: [u8; 8] = [117, 176, 212, 199, 245, 180, 133, 182];
pub const POSITION_LB_PAIR_OFFSET: usize = 8;
pub const POSITION_OWNER_OFFSET: usize = 40;

pub const EXPIRY_GRID: i64 = 300;
pub const ROUND_GRID: i64 = 900;
pub const ROUND_PHASE: i64 = 900; // stakes for 15 minutes, then a 15-minute measurement window
pub const ROUND_VOID_AFTER: i64 = 3600; // no price within 1 hour after close: void
pub const MIN_BET: u64 = USDC;
pub const RANGES: usize = 8;
pub const EDGES: usize = 7;

pub const MIN_C_BPS: u16 = 100;
pub const MAX_C_BPS: u16 = 3_000;
pub const APP_FEE_BPS: u64 = 1_000; // 10% of the premium to the treasury
pub const MAX_LOCK_BPS: u64 = 3_000; // locked <= 30% of NAV

pub const TIER_NEW: u8 = 0;
pub const TIER_EMERGING: u8 = 1;
pub const TIER_ESTABLISHED: u8 = 2;
pub const TIER_CORE: u8 = 3;
/// Maximum tenor per tier (SPEC 6.1): New 1h, Emerging 6h, Established 12h,
/// Core 24h (trial; 12h unless validation passed at 24h). The validated tenor
/// is set per market and can only be at or below this.
pub const TIER_MAX_TENOR: [u32; 4] = [3_600, 21_600, 43_200, 86_400];
pub const TENORS: [u32; 4] = [3_600, 21_600, 43_200, 86_400];
/// Demo-mode term on the flagged replay market only (SPEC 12).
pub const REPLAY_TENOR: u32 = 600;

pub const STATUS_ACTIVE: u8 = 0;
pub const STATUS_PAID: u8 = 1;
pub const STATUS_EXPIRED: u8 = 2;
pub const STATUS_VOID: u8 = 3;

pub const ROUND_OPEN: u8 = 0;
pub const ROUND_SETTLED: u8 = 1;
pub const ROUND_NO_WINNER: u8 = 2;
pub const ROUND_VOID: u8 = 3;

#[program]
pub mod safliq {
    use super::*;

    pub fn initialize(ctx: Context<Initialize>, oracle: Pubkey, quoter: Pubkey, bot: Pubkey, per_market_cap_bps: u16) -> Result<()> {
        require!(per_market_cap_bps > 0 && per_market_cap_bps as u64 <= MAX_LOCK_BPS, SafliqError::InvalidParams);
        let v = &mut ctx.accounts.vault_state;
        v.admin = ctx.accounts.admin.key();
        v.oracle = oracle;
        v.quoter = quoter;
        v.bot = bot;
        v.usdc_mint = ctx.accounts.usdc_mint.key();
        v.share_mint = ctx.accounts.share_mint.key();
        v.vault = ctx.accounts.vault.key();
        v.escrow = ctx.accounts.escrow.key();
        v.treasury = ctx.accounts.treasury.key();
        v.per_market_cap_bps = per_market_cap_bps;
        v.bump = ctx.bumps.vault_state;
        Ok(())
    }

    pub fn set_roles(ctx: Context<AdminVault>, oracle: Pubkey, quoter: Pubkey, bot: Pubkey) -> Result<()> {
        let v = &mut ctx.accounts.vault_state;
        v.oracle = oracle;
        v.quoter = quoter;
        v.bot = bot;
        Ok(())
    }

    /// Mints test USDC on devnet.
    pub fn faucet(ctx: Context<Faucet>, amount: u64) -> Result<()> {
        require!(amount > 0 && amount <= FAUCET_MAX, SafliqError::InvalidAmount);
        let seeds: &[&[u8]] = &[b"vault_state", &[ctx.accounts.vault_state.bump]];
        token::mint_to(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                MintTo {
                    mint: ctx.accounts.usdc_mint.to_account_info(),
                    to: ctx.accounts.user_usdc.to_account_info(),
                    authority: ctx.accounts.vault_state.to_account_info(),
                },
                &[seeds],
            ),
            amount,
        )
    }

    /// Underwriter deposit, priced on NAV (balance minus the rake balance).
    pub fn deposit(ctx: Context<Deposit>, amount: u64) -> Result<()> {
        require!(amount > 0, SafliqError::InvalidAmount);
        let nav = nav(&ctx.accounts.vault_state, ctx.accounts.vault.amount)?;
        let supply = ctx.accounts.share_mint.supply;
        let shares = if supply == 0 || nav == 0 { amount } else { math::mul_div(amount, supply, nav).ok_or(SafliqError::MathOverflow)? };
        require!(shares > 0, SafliqError::InvalidAmount);
        token::transfer(
            CpiContext::new(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.user_usdc.to_account_info(),
                    to: ctx.accounts.vault.to_account_info(),
                    authority: ctx.accounts.user.to_account_info(),
                },
            ),
            amount,
        )?;
        let seeds: &[&[u8]] = &[b"vault_state", &[ctx.accounts.vault_state.bump]];
        token::mint_to(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                MintTo {
                    mint: ctx.accounts.share_mint.to_account_info(),
                    to: ctx.accounts.user_shares.to_account_info(),
                    authority: ctx.accounts.vault_state.to_account_info(),
                },
                &[seeds],
            ),
            shares,
        )?;
        emit!(LiquidityChanged { user: ctx.accounts.user.key(), usdc: amount, shares, deposit: true });
        Ok(())
    }

    /// Underwriter withdrawal. Only unlocked NAV can leave.
    pub fn withdraw(ctx: Context<Withdraw>, shares: u64) -> Result<()> {
        require!(shares > 0, SafliqError::InvalidAmount);
        let v = &ctx.accounts.vault_state;
        let nav = nav(v, ctx.accounts.vault.amount)?;
        let supply = ctx.accounts.share_mint.supply;
        require!(supply > 0, SafliqError::InvalidAmount);
        let amount = math::mul_div(shares, nav, supply).ok_or(SafliqError::MathOverflow)?;
        require!(nav.checked_sub(amount).ok_or(SafliqError::MathOverflow)? >= v.locked, SafliqError::FundsLocked);
        token::burn(
            CpiContext::new(
                ctx.accounts.token_program.key(),
                Burn {
                    mint: ctx.accounts.share_mint.to_account_info(),
                    from: ctx.accounts.user_shares.to_account_info(),
                    authority: ctx.accounts.user.to_account_info(),
                },
            ),
            shares,
        )?;
        let seeds: &[&[u8]] = &[b"vault_state", &[v.bump]];
        token::transfer(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.vault.to_account_info(),
                    to: ctx.accounts.user_usdc.to_account_info(),
                    authority: ctx.accounts.vault_state.to_account_info(),
                },
                &[seeds],
            ),
            amount,
        )?;
        emit!(LiquidityChanged { user: ctx.accounts.user.key(), usdc: amount, shares, deposit: false });
        Ok(())
    }

    // ------------------------------------------------------------ markets

    pub fn init_market(
        ctx: Context<InitMarket>,
        mainnet_pool: Pubkey,
        lb_pair: Pubkey,
        token_mint: Pubkey,
        tier: u8,
        max_tenor_secs: u32,
        max_coverage: u64,
        replay: bool,
    ) -> Result<()> {
        check_tier(tier, max_tenor_secs)?;
        let m = &mut ctx.accounts.market;
        m.mainnet_pool = mainnet_pool;
        m.lb_pair = lb_pair;
        m.token_mint = token_mint;
        m.tier = tier;
        m.max_tenor_secs = max_tenor_secs;
        m.max_coverage = max_coverage;
        m.replay = replay;
        m.enabled = true;
        m.bump = ctx.bumps.market;
        Ok(())
    }

    /// Sets the tier and validated tenor (SPEC 6.8), the per-market coverage
    /// cap (0 = none; $100 for tiers that passed on fewer than 10 pools) and
    /// whether new cover is allowed.
    pub fn set_market(ctx: Context<SetMarket>, tier: u8, max_tenor_secs: u32, max_coverage: u64, enabled: bool) -> Result<()> {
        check_tier(tier, max_tenor_secs)?;
        let m = &mut ctx.accounts.market;
        m.tier = tier;
        m.max_tenor_secs = max_tenor_secs;
        m.max_coverage = max_coverage;
        m.enabled = enabled;
        Ok(())
    }

    /// Display price only (SPEC 8.4); never used for settlement.
    pub fn update_price(ctx: Context<UpdatePrice>, price: u64) -> Result<()> {
        require!(price > 0, SafliqError::InvalidPrice);
        let m = &mut ctx.accounts.market;
        m.last_price = price;
        m.last_price_ts = Clock::get()?.unix_timestamp;
        Ok(())
    }

    // -------------------------------------------------------------- cover

    #[allow(clippy::too_many_arguments)]
    pub fn buy_cover(
        ctx: Context<BuyCover>,
        c_bps: u16,
        tenor_secs: u32,
        v0: u64,
        v_curve: [u32; 16],
        entry_price: u64,
        expiry_ts: i64,
        premium: u64,
        subsidy: u64,
    ) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let nav = nav(&ctx.accounts.vault_state, ctx.accounts.vault.amount)?;
        let v = &mut ctx.accounts.vault_state;
        let m = &mut ctx.accounts.market;
        // 1. quoter signature is enforced by the account constraint.
        // 2.
        require!(m.enabled, SafliqError::MarketDisabled);
        // 3.
        require!((MIN_C_BPS..=MAX_C_BPS).contains(&c_bps), SafliqError::InvalidCoverShare);
        let tenor_ok = if m.replay && tenor_secs == REPLAY_TENOR {
            true
        } else {
            TENORS.contains(&tenor_secs) && tenor_secs <= m.max_tenor_secs
        };
        require!(tenor_ok, SafliqError::TenorTooLong);
        require!(expiry_ts % EXPIRY_GRID == 0, SafliqError::InvalidExpiry);
        let target = now.checked_add(tenor_secs as i64).ok_or(SafliqError::MathOverflow)?;
        require!((expiry_ts - target).abs() <= EXPIRY_GRID, SafliqError::InvalidExpiry);
        require!(entry_price > 0 && v0 > 0, SafliqError::InvalidAmount);
        // 4.
        require!(math::curve_valid(&v_curve), SafliqError::InvalidCurve);
        // 5.
        check_position(&ctx.accounts.position, &m.lb_pair, &ctx.accounts.user.key())?;
        // 6.
        let coverage = math::mul_div(c_bps as u64, v0, 10_000).ok_or(SafliqError::MathOverflow)?;
        require!(coverage > 0, SafliqError::InvalidAmount);
        let new_locked = v.locked.checked_add(coverage).ok_or(SafliqError::MathOverflow)?;
        let new_market = m.locked.checked_add(coverage).ok_or(SafliqError::MathOverflow)?;
        // NAV after the purchase does not count this premium: conservative.
        require!(new_locked <= math::mul_div(nav, MAX_LOCK_BPS, 10_000).ok_or(SafliqError::MathOverflow)?, SafliqError::VaultCapacity);
        require!(
            new_market <= math::mul_div(nav, v.per_market_cap_bps as u64, 10_000).ok_or(SafliqError::MathOverflow)?,
            SafliqError::MarketCapacity
        );
        require!(m.max_coverage == 0 || new_market <= m.max_coverage, SafliqError::MarketCapacity);
        // 7.
        require!(subsidy <= v.rake_balance, SafliqError::SubsidyTooLarge);
        require!(premium > 0, SafliqError::InvalidAmount);

        let fee = math::mul_div(premium, APP_FEE_BPS, 10_000).ok_or(SafliqError::MathOverflow)?;
        let to_vault = premium - fee;
        token::transfer(
            CpiContext::new(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.user_usdc.to_account_info(),
                    to: ctx.accounts.treasury.to_account_info(),
                    authority: ctx.accounts.user.to_account_info(),
                },
            ),
            fee,
        )?;
        token::transfer(
            CpiContext::new(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.user_usdc.to_account_info(),
                    to: ctx.accounts.vault.to_account_info(),
                    authority: ctx.accounts.user.to_account_info(),
                },
            ),
            to_vault,
        )?;
        // The subsidy moves from the rake balance into NAV: it pays part of
        // the premium the vault earns (SPEC 8.3). Principal is never touched.
        v.rake_balance -= subsidy;
        v.subsidies_total = v.subsidies_total.checked_add(subsidy).ok_or(SafliqError::MathOverflow)?;
        v.premiums_total = v.premiums_total.checked_add(to_vault).ok_or(SafliqError::MathOverflow)?;
        v.fees_total = v.fees_total.checked_add(fee).ok_or(SafliqError::MathOverflow)?;
        v.locked = new_locked;
        m.locked = new_market;
        let id = v.cover_count;
        v.cover_count = id.checked_add(1).ok_or(SafliqError::MathOverflow)?;

        let c = &mut ctx.accounts.cover;
        c.id = id;
        c.owner = ctx.accounts.user.key();
        c.market = m.key();
        c.position = ctx.accounts.position.key();
        c.entry_price = entry_price;
        c.c_bps = c_bps;
        c.v0 = v0;
        c.coverage = coverage;
        c.curve = v_curve;
        c.premium = premium;
        c.subsidy = subsidy;
        c.tenor_secs = tenor_secs;
        c.expiry_ts = expiry_ts;
        c.created_at = now;
        c.status = STATUS_ACTIVE;
        c.payout = 0;
        c.bump = ctx.bumps.cover;
        emit!(CoverBought { id, owner: c.owner, market: c.market, coverage, premium, subsidy, fee, expiry_ts });
        Ok(())
    }

    /// Write-once settlement price for (market, expiry). `price = 0` marks a
    /// token with no price anywhere for the last 60 minutes (SPEC 5.4).
    pub fn post_settlement_price(ctx: Context<PostSettlementPrice>, expiry_ts: i64, price: u64) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        require!(expiry_ts % EXPIRY_GRID == 0, SafliqError::InvalidExpiry);
        require!(now >= expiry_ts, SafliqError::TooEarly);
        let s = &mut ctx.accounts.settlement;
        s.market = ctx.accounts.market.key();
        s.expiry_ts = expiry_ts;
        s.price = price;
        s.posted_at = now;
        s.bump = ctx.bumps.settlement;
        Ok(())
    }

    /// Anyone. Pays the proportional payout from the stored curve.
    pub fn settle_cover(ctx: Context<SettleCover>) -> Result<()> {
        let c = &mut ctx.accounts.cover;
        require!(c.status == STATUS_ACTIVE, SafliqError::CoverNotActive);
        let s = &ctx.accounts.settlement;
        require!(s.expiry_ts == c.expiry_ts && s.market == c.market, SafliqError::WrongSettlement);
        let v = &mut ctx.accounts.vault_state;
        let m = &mut ctx.accounts.market;
        let position_ok = check_position(&ctx.accounts.position, &m.lb_pair, &c.owner).is_ok();
        let payout = if position_ok {
            math::proportional_payout(&c.curve, c.coverage, c.entry_price, s.price).ok_or(SafliqError::MathOverflow)?
        } else {
            0
        };
        require!(payout <= c.coverage, SafliqError::MathOverflow);
        if payout > 0 {
            let seeds: &[&[u8]] = &[b"vault_state", &[v.bump]];
            token::transfer(
                CpiContext::new_with_signer(
                    ctx.accounts.token_program.key(),
                    Transfer {
                        from: ctx.accounts.vault.to_account_info(),
                        to: ctx.accounts.owner_usdc.to_account_info(),
                        authority: v.to_account_info(),
                    },
                    &[seeds],
                ),
                payout,
            )?;
        }
        v.locked = v.locked.checked_sub(c.coverage).ok_or(SafliqError::MathOverflow)?;
        m.locked = m.locked.checked_sub(c.coverage).ok_or(SafliqError::MathOverflow)?;
        v.payouts_total = v.payouts_total.checked_add(payout).ok_or(SafliqError::MathOverflow)?;
        c.payout = payout;
        c.status = if !position_ok {
            STATUS_VOID
        } else if payout > 0 {
            STATUS_PAID
        } else {
            STATUS_EXPIRED
        };
        emit!(CoverSettled { id: c.id, owner: c.owner, payout, price: s.price, status: c.status });
        Ok(())
    }

    /// Admin: moves part of the rake balance into NAV. Never touches locked
    /// collateral (the rake is outside NAV; NAV only grows).
    pub fn sweep_rake(ctx: Context<AdminVault>, amount: u64) -> Result<()> {
        let v = &mut ctx.accounts.vault_state;
        require!(amount <= v.rake_balance, SafliqError::InvalidAmount);
        v.rake_balance -= amount;
        Ok(())
    }

    // ------------------------------------------------------------ predict

    /// Oracle: opens a round with its 7 ascending edges, fixed at open.
    pub fn init_round(ctx: Context<InitRound>, token_mint: Pubkey, open_ts: i64, edges: [u64; 7]) -> Result<()> {
        require!(open_ts % ROUND_GRID == 0, SafliqError::InvalidRound);
        require!(edges.windows(2).all(|w| w[0] < w[1]) && edges[0] > 0, SafliqError::InvalidRound);
        let r = &mut ctx.accounts.round;
        r.token_mint = token_mint;
        r.open_ts = open_ts;
        r.lock_ts = open_ts + ROUND_PHASE;
        r.close_ts = open_ts + 2 * ROUND_PHASE;
        r.edges = edges;
        r.status = ROUND_OPEN;
        r.bump = ctx.bumps.round;
        Ok(())
    }

    pub fn place_bet(ctx: Context<PlaceBet>, range: u8, amount: u64) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let r = &mut ctx.accounts.round;
        require!(r.status == ROUND_OPEN, SafliqError::RoundClosed);
        require!(now >= r.open_ts && now < r.lock_ts, SafliqError::RoundClosed);
        require!((range as usize) < RANGES, SafliqError::InvalidRange);
        require!(amount >= MIN_BET, SafliqError::InvalidAmount);
        token::transfer(
            CpiContext::new(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.user_usdc.to_account_info(),
                    to: ctx.accounts.escrow.to_account_info(),
                    authority: ctx.accounts.user.to_account_info(),
                },
            ),
            amount,
        )?;
        let b = &mut ctx.accounts.bet;
        if b.amount == 0 {
            b.owner = ctx.accounts.user.key();
            b.round = r.key();
            b.range = range;
            b.bot = ctx.accounts.user.key() == ctx.accounts.vault_state.bot;
            b.bump = ctx.bumps.bet;
            r.counts[range as usize] = r.counts[range as usize].checked_add(1).ok_or(SafliqError::MathOverflow)?;
        }
        b.amount = b.amount.checked_add(amount).ok_or(SafliqError::MathOverflow)?;
        r.totals[range as usize] = r.totals[range as usize].checked_add(amount).ok_or(SafliqError::MathOverflow)?;
        let v = &mut ctx.accounts.vault_state;
        v.escrow_owed = v.escrow_owed.checked_add(amount).ok_or(SafliqError::MathOverflow)?;
        emit!(BetPlaced { round: r.key(), owner: b.owner, range, amount, bot: b.bot });
        Ok(())
    }

    /// Oracle: the round's 5-minute TWAP, once, at or after close.
    pub fn post_round_price(ctx: Context<PostRoundPrice>, price: u64) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let r = &mut ctx.accounts.round;
        require!(r.status == ROUND_OPEN && r.price_posted_at == 0, SafliqError::AlreadyPosted);
        require!(now >= r.close_ts, SafliqError::TooEarly);
        require!(now < r.close_ts + ROUND_VOID_AFTER, SafliqError::RoundVoid);
        require!(price > 0, SafliqError::InvalidPrice);
        r.price = price;
        r.price_posted_at = now;
        Ok(())
    }

    /// Anyone. Finds the winning range and moves floor(0.2 L) to the rake
    /// balance, or marks NoWinner; without a price 1 hour after close, Void.
    pub fn settle_round(ctx: Context<SettleRound>) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let r = &mut ctx.accounts.round;
        require!(r.status == ROUND_OPEN, SafliqError::AlreadySettled);
        if r.price_posted_at == 0 {
            require!(now >= r.close_ts + ROUND_VOID_AFTER, SafliqError::TooEarly);
            r.status = ROUND_VOID;
            emit!(RoundSettled { round: r.key(), status: r.status, winner: 0, rake: 0 });
            return Ok(());
        }
        let winner = range_of(&r.edges, r.price);
        r.winner = winner;
        let total = r.totals.iter().try_fold(0u64, |a, x| a.checked_add(*x)).ok_or(SafliqError::MathOverflow)?;
        let w = r.totals[winner as usize];
        if w == 0 {
            r.status = ROUND_NO_WINNER;
            emit!(RoundSettled { round: r.key(), status: r.status, winner, rake: 0 });
            return Ok(());
        }
        let losing = total - w;
        let rake = math::rake_at_settle(losing);
        r.losing = losing;
        r.winning = w;
        r.rake = rake;
        r.status = ROUND_SETTLED;
        let v = &mut ctx.accounts.vault_state;
        if rake > 0 {
            move_escrow_to_vault(&ctx.accounts.escrow, &ctx.accounts.vault, v, &ctx.accounts.token_program, rake)?;
        }
        v.escrow_owed = v.escrow_owed.checked_sub(rake).ok_or(SafliqError::MathOverflow)?;
        v.rake_balance = v.rake_balance.checked_add(rake).ok_or(SafliqError::MathOverflow)?;
        v.rake_total = v.rake_total.checked_add(rake).ok_or(SafliqError::MathOverflow)?;
        r.owed = total - rake;
        emit!(RoundSettled { round: r.key(), status: r.status, winner, rake });
        Ok(())
    }

    /// Bettor: a winning bet gets stake + floor(0.8 L stake / W); NoWinner
    /// and Void rounds refund the stake. The last winning claim moves the
    /// rounding dust to the rake balance.
    pub fn claim(ctx: Context<Claim>) -> Result<()> {
        let r = &mut ctx.accounts.round;
        let b = &mut ctx.accounts.bet;
        require!(!b.claimed, SafliqError::AlreadyClaimed);
        let payout = match r.status {
            ROUND_SETTLED => {
                require!(b.range == r.winner, SafliqError::NothingToClaim);
                b.amount.checked_add(math::winner_share(r.losing, b.amount, r.winning).ok_or(SafliqError::MathOverflow)?).ok_or(SafliqError::MathOverflow)?
            }
            ROUND_NO_WINNER | ROUND_VOID => b.amount,
            _ => return err!(SafliqError::NotSettled),
        };
        b.claimed = true;
        let v = &mut ctx.accounts.vault_state;
        let seeds: &[&[u8]] = &[b"vault_state", &[v.bump]];
        token::transfer(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.escrow.to_account_info(),
                    to: ctx.accounts.owner_usdc.to_account_info(),
                    authority: v.to_account_info(),
                },
                &[seeds],
            ),
            payout,
        )?;
        v.escrow_owed = v.escrow_owed.checked_sub(payout).ok_or(SafliqError::MathOverflow)?;
        r.paid = r.paid.checked_add(payout).ok_or(SafliqError::MathOverflow)?;
        r.claims = r.claims.checked_add(1).ok_or(SafliqError::MathOverflow)?;
        if r.status == ROUND_SETTLED && r.claims == r.counts[r.winner as usize] {
            let dust = r.owed.checked_sub(r.paid).ok_or(SafliqError::MathOverflow)?;
            if dust > 0 {
                move_escrow_to_vault(&ctx.accounts.escrow, &ctx.accounts.vault, v, &ctx.accounts.token_program, dust)?;
                v.escrow_owed = v.escrow_owed.checked_sub(dust).ok_or(SafliqError::MathOverflow)?;
                v.rake_balance = v.rake_balance.checked_add(dust).ok_or(SafliqError::MathOverflow)?;
                v.rake_total = v.rake_total.checked_add(dust).ok_or(SafliqError::MathOverflow)?;
                r.rake = r.rake.checked_add(dust).ok_or(SafliqError::MathOverflow)?;
                r.paid = r.owed;
            }
        }
        emit!(Claimed { round: r.key(), owner: b.owner, payout });
        Ok(())
    }
}

/// Range index of a price: 0 below edge 0, i for edge[i-1] <= P < edge[i],
/// 7 at or above edge 6 (a lower edge is inclusive).
pub fn range_of(edges: &[u64; EDGES], price: u64) -> u8 {
    edges.iter().take_while(|e| price >= **e).count() as u8
}

fn check_tier(tier: u8, max_tenor_secs: u32) -> Result<()> {
    require!((tier as usize) < TIER_MAX_TENOR.len(), SafliqError::InvalidParams);
    require!(max_tenor_secs == 0 || TENORS.contains(&max_tenor_secs), SafliqError::InvalidParams);
    require!(max_tenor_secs <= TIER_MAX_TENOR[tier as usize], SafliqError::TenorTooLong);
    Ok(())
}

/// The position must be a live DLMM PositionV2 on the market's pool, owned
/// by `owner`.
fn check_position(info: &UncheckedAccount, lb_pair: &Pubkey, owner: &Pubkey) -> Result<()> {
    require_keys_eq!(*info.owner, DLMM_PROGRAM, SafliqError::InvalidPosition);
    let data = info.try_borrow_data()?;
    require!(data.len() >= POSITION_OWNER_OFFSET + 32, SafliqError::InvalidPosition);
    require!(data[..8] == POSITION_V2_DISC, SafliqError::InvalidPosition);
    require!(&data[POSITION_LB_PAIR_OFFSET..POSITION_LB_PAIR_OFFSET + 32] == lb_pair.as_ref(), SafliqError::InvalidPosition);
    require!(&data[POSITION_OWNER_OFFSET..POSITION_OWNER_OFFSET + 32] == owner.as_ref(), SafliqError::InvalidPosition);
    Ok(())
}

/// NAV = vault balance minus the rake balance (SPEC 8.3).
fn nav(v: &VaultState, balance: u64) -> Result<u64> {
    balance.checked_sub(v.rake_balance).ok_or_else(|| error!(SafliqError::MathOverflow))
}

fn move_escrow_to_vault<'info>(
    escrow: &Account<'info, TokenAccount>,
    vault: &Account<'info, TokenAccount>,
    v: &Account<'info, VaultState>,
    tp: &Program<'info, Token>,
    amount: u64,
) -> Result<()> {
    let seeds: &[&[u8]] = &[b"vault_state", &[v.bump]];
    token::transfer(
        CpiContext::new_with_signer(
            tp.key(),
            Transfer { from: escrow.to_account_info(), to: vault.to_account_info(), authority: v.to_account_info() },
            &[seeds],
        ),
        amount,
    )
}

// ---------------------------------------------------------------- accounts

#[account]
#[derive(InitSpace)]
pub struct VaultState {
    pub admin: Pubkey,
    pub oracle: Pubkey,
    pub quoter: Pubkey,
    pub bot: Pubkey,
    pub usdc_mint: Pubkey,
    pub share_mint: Pubkey,
    pub vault: Pubkey,
    pub escrow: Pubkey,
    pub treasury: Pubkey,
    pub per_market_cap_bps: u16,
    /// Sum of `coverage` over Active covers.
    pub locked: u64,
    /// Predict rake and dust, outside NAV; subsidies draw only on this.
    pub rake_balance: u64,
    /// What the Predict escrow owes: open stakes plus unclaimed payouts.
    pub escrow_owed: u64,
    pub premiums_total: u64,
    pub fees_total: u64,
    pub rake_total: u64,
    pub subsidies_total: u64,
    pub payouts_total: u64,
    pub cover_count: u64,
    pub bump: u8,
}

#[account]
#[derive(InitSpace)]
pub struct Market {
    pub mainnet_pool: Pubkey,
    pub lb_pair: Pubkey,
    pub token_mint: Pubkey,
    pub last_price: u64,
    pub last_price_ts: i64,
    pub locked: u64,
    /// 0 = no cap beyond the NAV caps.
    pub max_coverage: u64,
    pub enabled: bool,
    pub replay: bool,
    pub tier: u8,
    /// 0 = no cover on this market (LP stays open).
    pub max_tenor_secs: u32,
    pub bump: u8,
}

#[account]
#[derive(InitSpace)]
pub struct SettlementPrice {
    pub market: Pubkey,
    pub expiry_ts: i64,
    pub price: u64,
    pub posted_at: i64,
    pub bump: u8,
}

#[account]
#[derive(InitSpace)]
pub struct Cover {
    pub id: u64,
    pub owner: Pubkey,
    pub market: Pubkey,
    pub position: Pubkey,
    pub entry_price: u64,
    pub c_bps: u16,
    pub v0: u64,
    pub coverage: u64,
    pub curve: [u32; 16],
    pub premium: u64,
    pub subsidy: u64,
    pub tenor_secs: u32,
    pub expiry_ts: i64,
    pub created_at: i64,
    pub status: u8,
    pub payout: u64,
    pub bump: u8,
}

#[account]
#[derive(InitSpace)]
pub struct Round {
    pub token_mint: Pubkey,
    pub open_ts: i64,
    pub lock_ts: i64,
    pub close_ts: i64,
    pub edges: [u64; 7],
    pub totals: [u64; 8],
    pub counts: [u32; 8],
    pub status: u8,
    pub price: u64,
    pub price_posted_at: i64,
    pub winner: u8,
    pub losing: u64,
    pub winning: u64,
    pub rake: u64,
    /// Total - rake at settlement: what winners are owed in all.
    pub owed: u64,
    pub paid: u64,
    pub claims: u32,
    pub bump: u8,
}

#[account]
#[derive(InitSpace)]
pub struct Bet {
    pub owner: Pubkey,
    pub round: Pubkey,
    pub range: u8,
    pub amount: u64,
    pub claimed: bool,
    pub bot: bool,
    pub bump: u8,
}

#[derive(Accounts)]
pub struct Initialize<'info> {
    #[account(mut)]
    pub admin: Signer<'info>,
    #[account(init, payer = admin, space = 8 + VaultState::INIT_SPACE, seeds = [b"vault_state"], bump)]
    pub vault_state: Account<'info, VaultState>,
    #[account(init, payer = admin, seeds = [b"usdc_mint"], bump, mint::decimals = USDC_DECIMALS, mint::authority = vault_state)]
    pub usdc_mint: Account<'info, Mint>,
    #[account(init, payer = admin, seeds = [b"share_mint"], bump, mint::decimals = USDC_DECIMALS, mint::authority = vault_state)]
    pub share_mint: Account<'info, Mint>,
    #[account(init, payer = admin, seeds = [b"vault"], bump, token::mint = usdc_mint, token::authority = vault_state)]
    pub vault: Account<'info, TokenAccount>,
    #[account(init, payer = admin, seeds = [b"escrow"], bump, token::mint = usdc_mint, token::authority = vault_state)]
    pub escrow: Account<'info, TokenAccount>,
    /// Treasury: receives the 10% app fee. Any tUSDC account chosen by admin.
    #[account(init, payer = admin, seeds = [b"treasury"], bump, token::mint = usdc_mint, token::authority = admin)]
    pub treasury: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
    pub system_program: Program<'info, System>,
    pub rent: Sysvar<'info, Rent>,
}

#[derive(Accounts)]
pub struct AdminVault<'info> {
    pub admin: Signer<'info>,
    #[account(mut, seeds = [b"vault_state"], bump = vault_state.bump, has_one = admin @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
}

#[derive(Accounts)]
pub struct Faucet<'info> {
    #[account(mut)]
    pub user: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = usdc_mint)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut)]
    pub usdc_mint: Account<'info, Mint>,
    #[account(init_if_needed, payer = user, associated_token::mint = usdc_mint, associated_token::authority = user)]
    pub user_usdc: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
    pub associated_token_program: Program<'info, AssociatedToken>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct Deposit<'info> {
    #[account(mut)]
    pub user: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = vault, has_one = share_mint, has_one = usdc_mint)]
    pub vault_state: Account<'info, VaultState>,
    pub usdc_mint: Account<'info, Mint>,
    #[account(mut)]
    pub share_mint: Account<'info, Mint>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, token::mint = usdc_mint, token::authority = user)]
    pub user_usdc: Account<'info, TokenAccount>,
    #[account(init_if_needed, payer = user, associated_token::mint = share_mint, associated_token::authority = user)]
    pub user_shares: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
    pub associated_token_program: Program<'info, AssociatedToken>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct Withdraw<'info> {
    pub user: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = vault, has_one = share_mint, has_one = usdc_mint)]
    pub vault_state: Account<'info, VaultState>,
    pub usdc_mint: Account<'info, Mint>,
    #[account(mut)]
    pub share_mint: Account<'info, Mint>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, token::mint = usdc_mint, token::authority = user)]
    pub user_usdc: Account<'info, TokenAccount>,
    #[account(mut, token::mint = share_mint, token::authority = user)]
    pub user_shares: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
}

#[derive(Accounts)]
#[instruction(mainnet_pool: Pubkey)]
pub struct InitMarket<'info> {
    #[account(mut)]
    pub admin: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = admin @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
    #[account(init, payer = admin, space = 8 + Market::INIT_SPACE, seeds = [b"market", mainnet_pool.as_ref()], bump)]
    pub market: Account<'info, Market>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct SetMarket<'info> {
    pub admin: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = admin @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"market", market.mainnet_pool.as_ref()], bump = market.bump)]
    pub market: Account<'info, Market>,
}

#[derive(Accounts)]
pub struct UpdatePrice<'info> {
    pub oracle: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = oracle @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"market", market.mainnet_pool.as_ref()], bump = market.bump)]
    pub market: Account<'info, Market>,
}

#[derive(Accounts)]
pub struct BuyCover<'info> {
    #[account(mut)]
    pub user: Signer<'info>,
    pub quoter: Signer<'info>,
    #[account(mut, seeds = [b"vault_state"], bump = vault_state.bump, has_one = vault, has_one = treasury, has_one = quoter @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"market", market.mainnet_pool.as_ref()], bump = market.bump)]
    pub market: Account<'info, Market>,
    /// CHECK: owner, discriminator, lb_pair and owner fields checked in the handler.
    pub position: UncheckedAccount<'info>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut)]
    pub treasury: Account<'info, TokenAccount>,
    #[account(mut, token::mint = vault_state.usdc_mint, token::authority = user)]
    pub user_usdc: Account<'info, TokenAccount>,
    #[account(init, payer = user, space = 8 + Cover::INIT_SPACE, seeds = [b"cover", vault_state.cover_count.to_le_bytes().as_ref()], bump)]
    pub cover: Account<'info, Cover>,
    pub token_program: Program<'info, Token>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
#[instruction(expiry_ts: i64)]
pub struct PostSettlementPrice<'info> {
    #[account(mut)]
    pub oracle: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = oracle @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
    #[account(seeds = [b"market", market.mainnet_pool.as_ref()], bump = market.bump)]
    pub market: Account<'info, Market>,
    #[account(init, payer = oracle, space = 8 + SettlementPrice::INIT_SPACE, seeds = [b"settle", market.key().as_ref(), expiry_ts.to_le_bytes().as_ref()], bump)]
    pub settlement: Account<'info, SettlementPrice>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct SettleCover<'info> {
    pub cranker: Signer<'info>,
    #[account(mut, seeds = [b"vault_state"], bump = vault_state.bump, has_one = vault)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"market", market.mainnet_pool.as_ref()], bump = market.bump)]
    pub market: Account<'info, Market>,
    #[account(seeds = [b"settle", market.key().as_ref(), cover.expiry_ts.to_le_bytes().as_ref()], bump = settlement.bump)]
    pub settlement: Account<'info, SettlementPrice>,
    #[account(mut, seeds = [b"cover", cover.id.to_le_bytes().as_ref()], bump = cover.bump, has_one = market, has_one = position)]
    pub cover: Account<'info, Cover>,
    /// CHECK: re-checked in the handler; a closed or moved position voids the cover.
    pub position: UncheckedAccount<'info>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, token::mint = vault_state.usdc_mint, token::authority = cover.owner)]
    pub owner_usdc: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
}

#[derive(Accounts)]
#[instruction(token_mint: Pubkey, open_ts: i64)]
pub struct InitRound<'info> {
    #[account(mut)]
    pub oracle: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = oracle @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
    #[account(init, payer = oracle, space = 8 + Round::INIT_SPACE, seeds = [b"round", token_mint.as_ref(), open_ts.to_le_bytes().as_ref()], bump)]
    pub round: Account<'info, Round>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
#[instruction(range: u8)]
pub struct PlaceBet<'info> {
    #[account(mut)]
    pub user: Signer<'info>,
    #[account(mut, seeds = [b"vault_state"], bump = vault_state.bump, has_one = escrow)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"round", round.token_mint.as_ref(), round.open_ts.to_le_bytes().as_ref()], bump = round.bump)]
    pub round: Account<'info, Round>,
    #[account(init_if_needed, payer = user, space = 8 + Bet::INIT_SPACE, seeds = [b"bet", round.key().as_ref(), user.key().as_ref(), &[range]], bump)]
    pub bet: Account<'info, Bet>,
    #[account(mut)]
    pub escrow: Account<'info, TokenAccount>,
    #[account(mut, token::mint = vault_state.usdc_mint, token::authority = user)]
    pub user_usdc: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct PostRoundPrice<'info> {
    pub oracle: Signer<'info>,
    #[account(seeds = [b"vault_state"], bump = vault_state.bump, has_one = oracle @ SafliqError::Unauthorized)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"round", round.token_mint.as_ref(), round.open_ts.to_le_bytes().as_ref()], bump = round.bump)]
    pub round: Account<'info, Round>,
}

#[derive(Accounts)]
pub struct SettleRound<'info> {
    pub cranker: Signer<'info>,
    #[account(mut, seeds = [b"vault_state"], bump = vault_state.bump, has_one = escrow, has_one = vault)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"round", round.token_mint.as_ref(), round.open_ts.to_le_bytes().as_ref()], bump = round.bump)]
    pub round: Account<'info, Round>,
    #[account(mut)]
    pub escrow: Account<'info, TokenAccount>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
}

#[derive(Accounts)]
pub struct Claim<'info> {
    pub owner: Signer<'info>,
    #[account(mut, seeds = [b"vault_state"], bump = vault_state.bump, has_one = escrow, has_one = vault)]
    pub vault_state: Account<'info, VaultState>,
    #[account(mut, seeds = [b"round", round.token_mint.as_ref(), round.open_ts.to_le_bytes().as_ref()], bump = round.bump)]
    pub round: Account<'info, Round>,
    #[account(mut, seeds = [b"bet", round.key().as_ref(), owner.key().as_ref(), &[bet.range]], bump = bet.bump, has_one = owner, has_one = round)]
    pub bet: Account<'info, Bet>,
    #[account(mut)]
    pub escrow: Account<'info, TokenAccount>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, token::mint = vault_state.usdc_mint, token::authority = owner)]
    pub owner_usdc: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
}

// ------------------------------------------------------------------ events

#[event]
pub struct LiquidityChanged {
    pub user: Pubkey,
    pub usdc: u64,
    pub shares: u64,
    pub deposit: bool,
}

#[event]
pub struct CoverBought {
    pub id: u64,
    pub owner: Pubkey,
    pub market: Pubkey,
    pub coverage: u64,
    pub premium: u64,
    pub subsidy: u64,
    pub fee: u64,
    pub expiry_ts: i64,
}

#[event]
pub struct CoverSettled {
    pub id: u64,
    pub owner: Pubkey,
    pub payout: u64,
    pub price: u64,
    pub status: u8,
}

#[event]
pub struct BetPlaced {
    pub round: Pubkey,
    pub owner: Pubkey,
    pub range: u8,
    pub amount: u64,
    pub bot: bool,
}

#[event]
pub struct RoundSettled {
    pub round: Pubkey,
    pub status: u8,
    pub winner: u8,
    pub rake: u64,
}

#[event]
pub struct Claimed {
    pub round: Pubkey,
    pub owner: Pubkey,
    pub payout: u64,
}

// ------------------------------------------------------------------ errors

#[error_code]
pub enum SafliqError {
    #[msg("Signer is not allowed to do this")]
    Unauthorized,
    #[msg("Invalid parameters")]
    InvalidParams,
    #[msg("Price must be positive")]
    InvalidPrice,
    #[msg("Invalid amount")]
    InvalidAmount,
    #[msg("Market is disabled")]
    MarketDisabled,
    #[msg("Cover share must be 1% to 30%")]
    InvalidCoverShare,
    #[msg("Tenor is above the market's tier maximum")]
    TenorTooLong,
    #[msg("Expiry must sit on the 300 s grid within 300 s of now + tenor")]
    InvalidExpiry,
    #[msg("Value curve must start at 0, end at 1e6 and never decrease")]
    InvalidCurve,
    #[msg("Position is not a DLMM position of this pool owned by the user")]
    InvalidPosition,
    #[msg("Vault lock cap (30% of NAV) exceeded")]
    VaultCapacity,
    #[msg("Market cap exceeded")]
    MarketCapacity,
    #[msg("Subsidy above the rake balance")]
    SubsidyTooLarge,
    #[msg("Funds are locked for active covers")]
    FundsLocked,
    #[msg("Too early")]
    TooEarly,
    #[msg("Cover is not active")]
    CoverNotActive,
    #[msg("Settlement price does not match the cover")]
    WrongSettlement,
    #[msg("Invalid round")]
    InvalidRound,
    #[msg("Range must be 0..7")]
    InvalidRange,
    #[msg("Round is not taking bets")]
    RoundClosed,
    #[msg("Round price already posted")]
    AlreadyPosted,
    #[msg("Round is void: no price within 1 hour after close")]
    RoundVoid,
    #[msg("Round already settled")]
    AlreadySettled,
    #[msg("Round not settled")]
    NotSettled,
    #[msg("Bet already claimed")]
    AlreadyClaimed,
    #[msg("Nothing to claim")]
    NothingToClaim,
    #[msg("Math overflow")]
    MathOverflow,
}
