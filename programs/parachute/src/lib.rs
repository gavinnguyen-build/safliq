//! Parachute: liquidation cover for perp traders.
//!
//! A trader buys "cover" that pays `coverage` USDC if the SOL price touches
//! `strike` before `expires_at`. An LP vault takes the other side of every
//! cover: it collects premiums and pays claims. Every cover is fully
//! collateralised: buying it locks `coverage` inside the vault, so a claim can
//! never go unpaid.
//!
//! Prices are fixed-point with 6 decimals (`$182.50` = `182_500_000`), the
//! same as USDC amounts.

use anchor_lang::prelude::*;
use anchor_spl::associated_token::AssociatedToken;
use anchor_spl::token::{self, Burn, Mint, MintTo, Token, TokenAccount, Transfer};

pub mod pricing;
pub mod pyth;

declare_id!("8VKFRRQCt5G4fUnEnnuAbzFdyRUehJjokFfQnujbWvoq");

pub const USDC_DECIMALS: u8 = 6;
/// A price older than this cannot be used to buy or settle cover.
pub const MAX_PRICE_AGE_SECS: i64 = 120;
pub const MIN_DURATION_SECS: i64 = 60 * 60;
pub const MAX_DURATION_SECS: i64 = 7 * 24 * 60 * 60;
pub const MIN_COVERAGE: u64 = 1_000_000; // 1 USDC
pub const FAUCET_MAX: u64 = 10_000 * 1_000_000; // 10k test USDC per call

pub const DIRECTION_BELOW: u8 = 0; // protects a long: pays if price falls to strike
pub const DIRECTION_ABOVE: u8 = 1; // protects a short: pays if price rises to strike

pub const STATUS_ACTIVE: u8 = 0;
pub const STATUS_PAID: u8 = 1;
pub const STATUS_EXPIRED: u8 = 2;

#[program]
pub mod parachute {
    use super::*;

    pub fn initialize(
        ctx: Context<Initialize>,
        oracle_authority: Pubkey,
        fee_bps: u16,
        sigma_bps: u16,
        max_util_bps: u16,
    ) -> Result<()> {
        validate_params(fee_bps, sigma_bps, max_util_bps)?;
        let config = &mut ctx.accounts.config;
        config.admin = ctx.accounts.admin.key();
        config.oracle_authority = oracle_authority;
        config.usdc_mint = ctx.accounts.usdc_mint.key();
        config.share_mint = ctx.accounts.share_mint.key();
        config.vault = ctx.accounts.vault.key();
        config.fee_bps = fee_bps;
        config.sigma_bps = sigma_bps;
        config.max_util_bps = max_util_bps;
        config.price = 0;
        config.price_updated_at = 0;
        config.total_locked = 0;
        config.platform_fees = 0;
        config.cover_count = 0;
        config.bump = ctx.bumps.config;
        config.vault_bump = ctx.bumps.vault;
        config.usdc_mint_bump = ctx.bumps.usdc_mint;
        config.share_mint_bump = ctx.bumps.share_mint;
        Ok(())
    }

    pub fn set_params(
        ctx: Context<AdminOnly>,
        oracle_authority: Pubkey,
        fee_bps: u16,
        sigma_bps: u16,
        max_util_bps: u16,
    ) -> Result<()> {
        validate_params(fee_bps, sigma_bps, max_util_bps)?;
        let config = &mut ctx.accounts.config;
        config.oracle_authority = oracle_authority;
        config.fee_bps = fee_bps;
        config.sigma_bps = sigma_bps;
        config.max_util_bps = max_util_bps;
        Ok(())
    }

    /// Called by the off-chain oracle pusher with the latest SOL/USD price.
    pub fn update_price(ctx: Context<UpdatePrice>, price: u64) -> Result<()> {
        require!(price > 0, ParachuteError::InvalidPrice);
        let config = &mut ctx.accounts.config;
        config.price = price;
        config.price_updated_at = Clock::get()?.unix_timestamp;
        emit!(PriceUpdated { price, at: config.price_updated_at });
        Ok(())
    }

    /// Mints test USDC so anyone can try the app on devnet.
    pub fn faucet(ctx: Context<Faucet>, amount: u64) -> Result<()> {
        require!(amount > 0 && amount <= FAUCET_MAX, ParachuteError::InvalidAmount);
        let seeds: &[&[u8]] = &[b"config", &[ctx.accounts.config.bump]];
        token::mint_to(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                MintTo {
                    mint: ctx.accounts.usdc_mint.to_account_info(),
                    to: ctx.accounts.user_usdc.to_account_info(),
                    authority: ctx.accounts.config.to_account_info(),
                },
                &[seeds],
            ),
            amount,
        )
    }

    /// LP deposits USDC into the vault and receives vault shares.
    pub fn deposit(ctx: Context<Deposit>, amount: u64) -> Result<()> {
        require!(amount > 0, ParachuteError::InvalidAmount);
        let nav = net_assets(&ctx.accounts.config, ctx.accounts.vault.amount);
        let supply = ctx.accounts.share_mint.supply;
        let shares = if supply == 0 || nav == 0 {
            amount
        } else {
            mul_div(amount, supply, nav)?
        };
        require!(shares > 0, ParachuteError::InvalidAmount);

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
        let seeds: &[&[u8]] = &[b"config", &[ctx.accounts.config.bump]];
        token::mint_to(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                MintTo {
                    mint: ctx.accounts.share_mint.to_account_info(),
                    to: ctx.accounts.user_shares.to_account_info(),
                    authority: ctx.accounts.config.to_account_info(),
                },
                &[seeds],
            ),
            shares,
        )?;
        emit!(LiquidityChanged { user: ctx.accounts.user.key(), usdc: amount, shares, deposit: true });
        Ok(())
    }

    /// LP burns shares for USDC. Funds locked for active covers cannot leave.
    pub fn withdraw(ctx: Context<Withdraw>, shares: u64) -> Result<()> {
        require!(shares > 0, ParachuteError::InvalidAmount);
        let config = &ctx.accounts.config;
        let nav = net_assets(config, ctx.accounts.vault.amount);
        let supply = ctx.accounts.share_mint.supply;
        require!(supply > 0, ParachuteError::InvalidAmount);
        let amount = mul_div(shares, nav, supply)?;
        require!(
            nav.checked_sub(amount).ok_or(ParachuteError::MathOverflow)? >= config.total_locked,
            ParachuteError::FundsLocked
        );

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
        let seeds: &[&[u8]] = &[b"config", &[config.bump]];
        token::transfer(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.vault.to_account_info(),
                    to: ctx.accounts.user_usdc.to_account_info(),
                    authority: ctx.accounts.config.to_account_info(),
                },
                &[seeds],
            ),
            amount,
        )?;
        emit!(LiquidityChanged { user: ctx.accounts.user.key(), usdc: amount, shares, deposit: false });
        Ok(())
    }

    /// Trader buys cover. The premium is priced on-chain from the current
    /// oracle price, the distance to the strike, the duration and how much of
    /// the vault is already in use.
    pub fn buy_cover(
        ctx: Context<BuyCover>,
        strike: u64,
        direction: u8,
        coverage: u64,
        duration_secs: i64,
        max_premium: u64,
    ) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let nav = net_assets(&ctx.accounts.config, ctx.accounts.vault.amount);
        let config = &mut ctx.accounts.config;
        require_fresh_price(config, now)?;
        require!(coverage >= MIN_COVERAGE, ParachuteError::InvalidAmount);
        require!(
            (MIN_DURATION_SECS..=MAX_DURATION_SECS).contains(&duration_secs),
            ParachuteError::InvalidDuration
        );
        let spot = config.price;
        match direction {
            DIRECTION_BELOW => require!(strike < spot && strike >= spot / 2, ParachuteError::InvalidStrike),
            DIRECTION_ABOVE => require!(strike > spot && strike <= spot.saturating_mul(2), ParachuteError::InvalidStrike),
            _ => return err!(ParachuteError::InvalidDirection),
        }

        let new_locked = config.total_locked.checked_add(coverage).ok_or(ParachuteError::MathOverflow)?;
        let capacity = mul_div(nav, config.max_util_bps as u64, 10_000)?;
        require!(new_locked <= capacity, ParachuteError::VaultCapacity);

        let util_bps = if nav == 0 { 10_000 } else { mul_div(config.total_locked, 10_000, nav)? };
        let price_ppm = pricing::yes_price_ppm(spot, strike, duration_secs, config.sigma_bps, util_bps);
        let premium = mul_div(coverage, price_ppm, 1_000_000)?;
        require!(premium > 0, ParachuteError::InvalidAmount);
        require!(premium <= max_premium, ParachuteError::SlippageExceeded);
        // Platform fee is carved out of the premium the vault earns. Its rate
        // depends on this wallet's lifetime cover volume before this purchase.
        let stats = &mut ctx.accounts.trader_stats;
        if stats.owner == Pubkey::default() {
            stats.owner = ctx.accounts.user.key();
            stats.bump = ctx.bumps.trader_stats;
        }
        let fee_bps = fee_bps_for_volume(config.fee_bps, stats.total_coverage);
        let fee = mul_div(premium, fee_bps as u64, 10_000)?;
        stats.total_coverage = stats.total_coverage.checked_add(coverage).ok_or(ParachuteError::MathOverflow)?;
        stats.covers_bought = stats.covers_bought.saturating_add(1);

        token::transfer(
            CpiContext::new(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.user_usdc.to_account_info(),
                    to: ctx.accounts.vault.to_account_info(),
                    authority: ctx.accounts.user.to_account_info(),
                },
            ),
            premium,
        )?;

        let id = config.cover_count;
        config.cover_count = id.checked_add(1).ok_or(ParachuteError::MathOverflow)?;
        config.total_locked = new_locked;
        config.platform_fees = config.platform_fees.checked_add(fee).ok_or(ParachuteError::MathOverflow)?;

        let cover = &mut ctx.accounts.cover;
        cover.id = id;
        cover.owner = ctx.accounts.user.key();
        cover.strike = strike;
        cover.direction = direction;
        cover.coverage = coverage;
        cover.premium = premium;
        cover.spot_at_purchase = spot;
        cover.created_at = now;
        cover.expires_at = now + duration_secs;
        cover.status = STATUS_ACTIVE;
        cover.bump = ctx.bumps.cover;

        emit!(CoverBought {
            id,
            owner: cover.owner,
            strike,
            direction,
            coverage,
            premium,
            platform_fee: fee,
            fee_bps,
            expires_at: cover.expires_at,
        });
        Ok(())
    }

    /// Pays out a cover whose strike has been touched. Anyone can call it;
    /// the keeper bot calls it as soon as the oracle price crosses the strike.
    pub fn settle_cover(ctx: Context<SettleCover>) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let config = &mut ctx.accounts.config;
        let cover = &mut ctx.accounts.cover;
        require!(cover.status == STATUS_ACTIVE, ParachuteError::CoverNotActive);
        require!(now <= cover.expires_at, ParachuteError::CoverExpired);
        require_fresh_price(config, now)?;
        require!(config.price_updated_at >= cover.created_at, ParachuteError::StalePrice);
        let touched = match cover.direction {
            DIRECTION_BELOW => config.price <= cover.strike,
            _ => config.price >= cover.strike,
        };
        require!(touched, ParachuteError::StrikeNotTouched);

        let seeds: &[&[u8]] = &[b"config", &[config.bump]];
        token::transfer(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.vault.to_account_info(),
                    to: ctx.accounts.owner_usdc.to_account_info(),
                    authority: config.to_account_info(),
                },
                &[seeds],
            ),
            cover.coverage,
        )?;
        config.total_locked = config.total_locked.checked_sub(cover.coverage).ok_or(ParachuteError::MathOverflow)?;
        cover.status = STATUS_PAID;
        emit!(CoverSettled { id: cover.id, owner: cover.owner, payout: cover.coverage, price: config.price });
        Ok(())
    }

    /// Pays out a cover using Pyth's own SOL/USD account as the price, so the
    /// payout does not depend on the keeper or on any RPC being honest: the
    /// program checks the account owner, feed id, full verification,
    /// freshness and confidence itself. Anyone can call it.
    pub fn settle_cover_pyth(ctx: Context<SettleCoverPyth>) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let info = &ctx.accounts.price_update;
        require_keys_eq!(*info.owner, pyth::RECEIVER_PROGRAM, ParachuteError::InvalidPythAccount);
        let p = pyth::parse_price_update(&info.try_borrow_data()?).map_err(|_| error!(ParachuteError::InvalidPythAccount))?;

        let config = &mut ctx.accounts.config;
        let cover = &mut ctx.accounts.cover;
        require!(cover.status == STATUS_ACTIVE, ParachuteError::CoverNotActive);
        require!(now <= cover.expires_at, ParachuteError::CoverExpired);
        require!(now - p.publish_time <= MAX_PRICE_AGE_SECS, ParachuteError::StalePrice);
        require!(
            p.publish_time >= cover.created_at && p.publish_time <= cover.expires_at,
            ParachuteError::StalePrice
        );
        // Reject prices Pyth itself is unsure about (confidence wider than 2%).
        require!(p.conf.saturating_mul(50) <= p.price, ParachuteError::PriceUncertain);
        let touched = match cover.direction {
            DIRECTION_BELOW => p.price <= cover.strike,
            _ => p.price >= cover.strike,
        };
        require!(touched, ParachuteError::StrikeNotTouched);

        let seeds: &[&[u8]] = &[b"config", &[config.bump]];
        token::transfer(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.vault.to_account_info(),
                    to: ctx.accounts.owner_usdc.to_account_info(),
                    authority: config.to_account_info(),
                },
                &[seeds],
            ),
            cover.coverage,
        )?;
        config.total_locked = config.total_locked.checked_sub(cover.coverage).ok_or(ParachuteError::MathOverflow)?;
        cover.status = STATUS_PAID;
        emit!(CoverSettled { id: cover.id, owner: cover.owner, payout: cover.coverage, price: p.price });
        Ok(())
    }

    /// Releases the locked collateral of a cover that expired untouched.
    /// The premium stays in the vault as LP profit.
    pub fn expire_cover(ctx: Context<ExpireCover>) -> Result<()> {
        let now = Clock::get()?.unix_timestamp;
        let config = &mut ctx.accounts.config;
        let cover = &mut ctx.accounts.cover;
        require!(cover.status == STATUS_ACTIVE, ParachuteError::CoverNotActive);
        require!(now > cover.expires_at, ParachuteError::CoverNotExpired);
        config.total_locked = config.total_locked.checked_sub(cover.coverage).ok_or(ParachuteError::MathOverflow)?;
        cover.status = STATUS_EXPIRED;
        emit!(CoverExpired { id: cover.id, owner: cover.owner });
        Ok(())
    }

    /// Moves accrued platform fees out of the vault to the admin.
    pub fn claim_fees(ctx: Context<ClaimFees>) -> Result<()> {
        let config = &mut ctx.accounts.config;
        let amount = config.platform_fees;
        require!(amount > 0, ParachuteError::InvalidAmount);
        let seeds: &[&[u8]] = &[b"config", &[config.bump]];
        token::transfer(
            CpiContext::new_with_signer(
                ctx.accounts.token_program.key(),
                Transfer {
                    from: ctx.accounts.vault.to_account_info(),
                    to: ctx.accounts.admin_usdc.to_account_info(),
                    authority: config.to_account_info(),
                },
                &[seeds],
            ),
            amount,
        )?;
        config.platform_fees = 0;
        Ok(())
    }
}

/// Volume tiers for the platform fee, as a share of `config.fee_bps`:
/// under $10k lifetime cover pays the full rate, $10k–$100k pays 75% of it,
/// $100k and above pays 50%. With `fee_bps = 1000` that is 10% / 7.5% / 5%.
pub const FEE_TIER_1_VOLUME: u64 = 10_000 * 1_000_000;
pub const FEE_TIER_2_VOLUME: u64 = 100_000 * 1_000_000;

pub fn fee_bps_for_volume(max_fee_bps: u16, lifetime_coverage: u64) -> u16 {
    if lifetime_coverage >= FEE_TIER_2_VOLUME {
        max_fee_bps / 2
    } else if lifetime_coverage >= FEE_TIER_1_VOLUME {
        (max_fee_bps as u32 * 3 / 4) as u16
    } else {
        max_fee_bps
    }
}

fn validate_params(fee_bps: u16, sigma_bps: u16, max_util_bps: u16) -> Result<()> {
    require!(fee_bps <= 5_000, ParachuteError::InvalidParams);
    require!(sigma_bps > 0 && sigma_bps <= 5_000, ParachuteError::InvalidParams);
    require!(max_util_bps > 0 && max_util_bps <= 10_000, ParachuteError::InvalidParams);
    Ok(())
}

fn require_fresh_price(config: &Config, now: i64) -> Result<()> {
    require!(config.price > 0, ParachuteError::StalePrice);
    require!(now - config.price_updated_at <= MAX_PRICE_AGE_SECS, ParachuteError::StalePrice);
    Ok(())
}

/// Vault assets that belong to LPs: the token balance minus fees owed to the
/// platform. Locked collateral is still part of NAV until it is paid out.
fn net_assets(config: &Config, vault_balance: u64) -> u64 {
    vault_balance.saturating_sub(config.platform_fees)
}

fn mul_div(a: u64, b: u64, c: u64) -> Result<u64> {
    require!(c > 0, ParachuteError::MathOverflow);
    let v = (a as u128) * (b as u128) / (c as u128);
    u64::try_from(v).map_err(|_| error!(ParachuteError::MathOverflow))
}

// ---------------------------------------------------------------- accounts

#[account]
#[derive(InitSpace)]
pub struct Config {
    pub admin: Pubkey,
    pub oracle_authority: Pubkey,
    pub usdc_mint: Pubkey,
    pub share_mint: Pubkey,
    pub vault: Pubkey,
    pub fee_bps: u16,
    /// Daily SOL volatility used for pricing, in bps (450 = 4.5%).
    pub sigma_bps: u16,
    /// Max share of NAV that can be locked for active covers, in bps.
    pub max_util_bps: u16,
    pub price: u64,
    pub price_updated_at: i64,
    pub total_locked: u64,
    pub platform_fees: u64,
    pub cover_count: u64,
    pub bump: u8,
    pub vault_bump: u8,
    pub usdc_mint_bump: u8,
    pub share_mint_bump: u8,
}

/// Lifetime cover volume of one wallet, used for volume-based fee tiers.
#[account]
#[derive(InitSpace)]
pub struct TraderStats {
    pub owner: Pubkey,
    pub total_coverage: u64,
    pub covers_bought: u64,
    pub bump: u8,
}

#[account]
#[derive(InitSpace)]
pub struct Cover {
    pub id: u64,
    pub owner: Pubkey,
    pub strike: u64,
    pub direction: u8,
    pub coverage: u64,
    pub premium: u64,
    pub spot_at_purchase: u64,
    pub created_at: i64,
    pub expires_at: i64,
    pub status: u8,
    pub bump: u8,
}

#[derive(Accounts)]
pub struct Initialize<'info> {
    #[account(mut)]
    pub admin: Signer<'info>,
    #[account(init, payer = admin, space = 8 + Config::INIT_SPACE, seeds = [b"config"], bump)]
    pub config: Account<'info, Config>,
    #[account(
        init, payer = admin, seeds = [b"usdc_mint"], bump,
        mint::decimals = USDC_DECIMALS, mint::authority = config,
    )]
    pub usdc_mint: Account<'info, Mint>,
    #[account(
        init, payer = admin, seeds = [b"share_mint"], bump,
        mint::decimals = USDC_DECIMALS, mint::authority = config,
    )]
    pub share_mint: Account<'info, Mint>,
    #[account(
        init, payer = admin, seeds = [b"vault"], bump,
        token::mint = usdc_mint, token::authority = config,
    )]
    pub vault: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
    pub system_program: Program<'info, System>,
    pub rent: Sysvar<'info, Rent>,
}

#[derive(Accounts)]
pub struct AdminOnly<'info> {
    pub admin: Signer<'info>,
    #[account(mut, seeds = [b"config"], bump = config.bump, has_one = admin @ ParachuteError::Unauthorized)]
    pub config: Account<'info, Config>,
}

#[derive(Accounts)]
pub struct UpdatePrice<'info> {
    pub oracle_authority: Signer<'info>,
    #[account(
        mut, seeds = [b"config"], bump = config.bump,
        has_one = oracle_authority @ ParachuteError::Unauthorized,
    )]
    pub config: Account<'info, Config>,
}

#[derive(Accounts)]
pub struct Faucet<'info> {
    #[account(mut)]
    pub user: Signer<'info>,
    #[account(seeds = [b"config"], bump = config.bump, has_one = usdc_mint)]
    pub config: Account<'info, Config>,
    #[account(mut)]
    pub usdc_mint: Account<'info, Mint>,
    #[account(
        init_if_needed, payer = user,
        associated_token::mint = usdc_mint, associated_token::authority = user,
    )]
    pub user_usdc: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
    pub associated_token_program: Program<'info, AssociatedToken>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct Deposit<'info> {
    #[account(mut)]
    pub user: Signer<'info>,
    #[account(seeds = [b"config"], bump = config.bump, has_one = vault, has_one = share_mint, has_one = usdc_mint)]
    pub config: Account<'info, Config>,
    pub usdc_mint: Account<'info, Mint>,
    #[account(mut)]
    pub share_mint: Account<'info, Mint>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, token::mint = usdc_mint, token::authority = user)]
    pub user_usdc: Account<'info, TokenAccount>,
    #[account(
        init_if_needed, payer = user,
        associated_token::mint = share_mint, associated_token::authority = user,
    )]
    pub user_shares: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
    pub associated_token_program: Program<'info, AssociatedToken>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct Withdraw<'info> {
    pub user: Signer<'info>,
    #[account(seeds = [b"config"], bump = config.bump, has_one = vault, has_one = share_mint, has_one = usdc_mint)]
    pub config: Account<'info, Config>,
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
pub struct BuyCover<'info> {
    #[account(mut)]
    pub user: Signer<'info>,
    #[account(mut, seeds = [b"config"], bump = config.bump, has_one = vault, has_one = usdc_mint)]
    pub config: Account<'info, Config>,
    pub usdc_mint: Account<'info, Mint>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, token::mint = usdc_mint, token::authority = user)]
    pub user_usdc: Account<'info, TokenAccount>,
    #[account(
        init, payer = user, space = 8 + Cover::INIT_SPACE,
        seeds = [b"cover", config.cover_count.to_le_bytes().as_ref()], bump,
    )]
    pub cover: Account<'info, Cover>,
    #[account(
        init_if_needed, payer = user, space = 8 + TraderStats::INIT_SPACE,
        seeds = [b"trader", user.key().as_ref()], bump,
    )]
    pub trader_stats: Account<'info, TraderStats>,
    pub token_program: Program<'info, Token>,
    pub system_program: Program<'info, System>,
}

#[derive(Accounts)]
pub struct SettleCover<'info> {
    /// Anyone can crank a settlement.
    pub cranker: Signer<'info>,
    #[account(mut, seeds = [b"config"], bump = config.bump, has_one = vault, has_one = usdc_mint)]
    pub config: Account<'info, Config>,
    pub usdc_mint: Account<'info, Mint>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, seeds = [b"cover", cover.id.to_le_bytes().as_ref()], bump = cover.bump)]
    pub cover: Account<'info, Cover>,
    #[account(
        mut,
        associated_token::mint = usdc_mint,
        associated_token::authority = cover.owner,
    )]
    pub owner_usdc: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
}

#[derive(Accounts)]
pub struct SettleCoverPyth<'info> {
    /// Anyone can crank a settlement.
    pub cranker: Signer<'info>,
    #[account(mut, seeds = [b"config"], bump = config.bump, has_one = vault, has_one = usdc_mint)]
    pub config: Account<'info, Config>,
    pub usdc_mint: Account<'info, Mint>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, seeds = [b"cover", cover.id.to_le_bytes().as_ref()], bump = cover.bump)]
    pub cover: Account<'info, Cover>,
    #[account(
        mut,
        associated_token::mint = usdc_mint,
        associated_token::authority = cover.owner,
    )]
    pub owner_usdc: Account<'info, TokenAccount>,
    /// CHECK: owner, discriminator, feed id and verification level are
    /// checked in the handler.
    pub price_update: UncheckedAccount<'info>,
    pub token_program: Program<'info, Token>,
}

#[derive(Accounts)]
pub struct ExpireCover<'info> {
    pub cranker: Signer<'info>,
    #[account(mut, seeds = [b"config"], bump = config.bump)]
    pub config: Account<'info, Config>,
    #[account(mut, seeds = [b"cover", cover.id.to_le_bytes().as_ref()], bump = cover.bump)]
    pub cover: Account<'info, Cover>,
}

#[derive(Accounts)]
pub struct ClaimFees<'info> {
    pub admin: Signer<'info>,
    #[account(
        mut, seeds = [b"config"], bump = config.bump,
        has_one = admin @ ParachuteError::Unauthorized, has_one = vault, has_one = usdc_mint,
    )]
    pub config: Account<'info, Config>,
    pub usdc_mint: Account<'info, Mint>,
    #[account(mut)]
    pub vault: Account<'info, TokenAccount>,
    #[account(mut, token::mint = usdc_mint)]
    pub admin_usdc: Account<'info, TokenAccount>,
    pub token_program: Program<'info, Token>,
}

// ------------------------------------------------------------------ events

#[event]
pub struct PriceUpdated {
    pub price: u64,
    pub at: i64,
}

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
    pub strike: u64,
    pub direction: u8,
    pub coverage: u64,
    pub premium: u64,
    pub platform_fee: u64,
    pub fee_bps: u16,
    pub expires_at: i64,
}

#[event]
pub struct CoverSettled {
    pub id: u64,
    pub owner: Pubkey,
    pub payout: u64,
    pub price: u64,
}

#[event]
pub struct CoverExpired {
    pub id: u64,
    pub owner: Pubkey,
}

// ------------------------------------------------------------------ errors

#[error_code]
pub enum ParachuteError {
    #[msg("Signer is not allowed to do this")]
    Unauthorized,
    #[msg("Invalid parameters")]
    InvalidParams,
    #[msg("Price must be positive")]
    InvalidPrice,
    #[msg("Oracle price is missing or stale")]
    StalePrice,
    #[msg("Invalid amount")]
    InvalidAmount,
    #[msg("Duration must be between 1 hour and 7 days")]
    InvalidDuration,
    #[msg("Strike must be below spot for longs and above spot for shorts, within 50%")]
    InvalidStrike,
    #[msg("Direction must be 0 (below) or 1 (above)")]
    InvalidDirection,
    #[msg("Vault has no capacity left for this coverage")]
    VaultCapacity,
    #[msg("Premium is above the maximum you accepted")]
    SlippageExceeded,
    #[msg("Funds are locked for active covers")]
    FundsLocked,
    #[msg("Cover is not active")]
    CoverNotActive,
    #[msg("Cover has expired")]
    CoverExpired,
    #[msg("Cover has not expired yet")]
    CoverNotExpired,
    #[msg("Oracle price has not touched the strike")]
    StrikeNotTouched,
    #[msg("Price account is not a verified Pyth SOL/USD update")]
    InvalidPythAccount,
    #[msg("Pyth confidence interval is too wide")]
    PriceUncertain,
    #[msg("Math overflow")]
    MathOverflow,
}
