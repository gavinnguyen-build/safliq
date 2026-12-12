//! End-to-end tests of the Parachute program on LiteSVM.

use {
    anchor_lang::{
        prelude::{Clock, Pubkey},
        solana_program::{instruction::Instruction, system_program},
        AccountDeserialize, InstructionData, ToAccountMetas,
    },
    anchor_spl::associated_token::get_associated_token_address,
    litesvm::LiteSVM,
    parachute::{Config, Cover, TraderStats, DIRECTION_ABOVE, DIRECTION_BELOW, STATUS_ACTIVE, STATUS_EXPIRED, STATUS_PAID},
    solana_keypair::Keypair,
    solana_message::{Message, VersionedMessage},
    solana_signer::Signer,
    solana_transaction::versioned::VersionedTransaction,
};

const USDC: u64 = 1_000_000;
const PRICE: u64 = 1_000_000; // $1 in price units
const T0: i64 = 1_765_000_000;

struct Env {
    svm: LiteSVM,
    admin: Keypair,
    oracle: Keypair,
    config: Pubkey,
    usdc_mint: Pubkey,
    share_mint: Pubkey,
    vault: Pubkey,
}

fn pda(seed: &[u8]) -> Pubkey {
    Pubkey::find_program_address(&[seed], &parachute::id()).0
}

fn trader_pda(owner: &Pubkey) -> Pubkey {
    Pubkey::find_program_address(&[b"trader", owner.as_ref()], &parachute::id()).0
}

fn cover_pda(id: u64) -> Pubkey {
    Pubkey::find_program_address(&[b"cover", &id.to_le_bytes()], &parachute::id()).0
}

impl Env {
    fn new() -> Self {
        let mut svm = LiteSVM::new();
        let bytes = include_bytes!(concat!(env!("CARGO_TARGET_TMPDIR"), "/../deploy/parachute.so"));
        svm.add_program(parachute::id(), bytes).unwrap();
        let admin = Keypair::new();
        let oracle = Keypair::new();
        svm.airdrop(&admin.pubkey(), 10_000_000_000).unwrap();
        svm.airdrop(&oracle.pubkey(), 1_000_000_000).unwrap();
        let mut env = Env {
            svm,
            admin,
            oracle,
            config: pda(b"config"),
            usdc_mint: pda(b"usdc_mint"),
            share_mint: pda(b"share_mint"),
            vault: pda(b"vault"),
        };
        env.set_time(T0);
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::Initialize {
                oracle_authority: env.oracle.pubkey(),
                fee_bps: 1_000,
                sigma_bps: 450,
                max_util_bps: 3_000,
            }
            .data(),
            parachute::accounts::Initialize {
                admin: env.admin.pubkey(),
                config: env.config,
                usdc_mint: env.usdc_mint,
                share_mint: env.share_mint,
                vault: env.vault,
                token_program: anchor_spl::token::ID,
                system_program: system_program::ID,
                rent: anchor_lang::prelude::rent::ID,
            }
            .to_account_metas(None),
        );
        let admin = env.admin.insecure_clone();
        env.send(&[ix], &admin).expect("initialize");
        env
    }

    fn set_time(&mut self, ts: i64) {
        let mut clock: Clock = self.svm.get_sysvar();
        clock.unix_timestamp = ts;
        self.svm.set_sysvar(&clock);
    }

    fn send(&mut self, ixs: &[Instruction], signer: &Keypair) -> Result<(), String> {
        let bh = self.svm.latest_blockhash();
        let msg = Message::new_with_blockhash(ixs, Some(&signer.pubkey()), &bh);
        let tx = VersionedTransaction::try_new(VersionedMessage::Legacy(msg), &[signer]).unwrap();
        let res = self.svm.send_transaction(tx).map(|_| ()).map_err(|e| format!("{:?}", e.meta.logs));
        self.svm.expire_blockhash();
        res
    }

    fn user(&mut self, usdc: u64) -> Keypair {
        let kp = Keypair::new();
        self.svm.airdrop(&kp.pubkey(), 1_000_000_000).unwrap();
        if usdc > 0 {
            let ix = Instruction::new_with_bytes(
                parachute::id(),
                &parachute::instruction::Faucet { amount: usdc }.data(),
                parachute::accounts::Faucet {
                    user: kp.pubkey(),
                    config: self.config,
                    usdc_mint: self.usdc_mint,
                    user_usdc: self.ata(&kp.pubkey(), &self.usdc_mint),
                    token_program: anchor_spl::token::ID,
                    associated_token_program: anchor_spl::associated_token::ID,
                    system_program: system_program::ID,
                }
                .to_account_metas(None),
            );
            self.send(&[ix], &kp).expect("faucet");
        }
        kp
    }

    fn ata(&self, owner: &Pubkey, mint: &Pubkey) -> Pubkey {
        get_associated_token_address(owner, mint)
    }

    fn balance(&self, token_account: &Pubkey) -> u64 {
        match self.svm.get_account(token_account) {
            Some(acc) => u64::from_le_bytes(acc.data[64..72].try_into().unwrap()),
            None => 0,
        }
    }

    fn usdc(&self, owner: &Pubkey) -> u64 {
        self.balance(&self.ata(owner, &self.usdc_mint))
    }

    fn config(&self) -> Config {
        let acc = self.svm.get_account(&self.config).unwrap();
        Config::try_deserialize(&mut acc.data.as_slice()).unwrap()
    }

    fn cover(&self, id: u64) -> Cover {
        let acc = self.svm.get_account(&cover_pda(id)).unwrap();
        Cover::try_deserialize(&mut acc.data.as_slice()).unwrap()
    }

    fn push_price(&mut self, price: u64) -> Result<(), String> {
        self.push_price_as(price, &self.oracle.insecure_clone())
    }

    fn push_price_as(&mut self, price: u64, signer: &Keypair) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::UpdatePrice { price }.data(),
            parachute::accounts::UpdatePrice { oracle_authority: signer.pubkey(), config: self.config }
                .to_account_metas(None),
        );
        self.send(&[ix], signer)
    }

    fn deposit(&mut self, lp: &Keypair, amount: u64) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::Deposit { amount }.data(),
            parachute::accounts::Deposit {
                user: lp.pubkey(),
                config: self.config,
                usdc_mint: self.usdc_mint,
                share_mint: self.share_mint,
                vault: self.vault,
                user_usdc: self.ata(&lp.pubkey(), &self.usdc_mint),
                user_shares: self.ata(&lp.pubkey(), &self.share_mint),
                token_program: anchor_spl::token::ID,
                associated_token_program: anchor_spl::associated_token::ID,
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], lp)
    }

    fn withdraw(&mut self, lp: &Keypair, shares: u64) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::Withdraw { shares }.data(),
            parachute::accounts::Withdraw {
                user: lp.pubkey(),
                config: self.config,
                usdc_mint: self.usdc_mint,
                share_mint: self.share_mint,
                vault: self.vault,
                user_usdc: self.ata(&lp.pubkey(), &self.usdc_mint),
                user_shares: self.ata(&lp.pubkey(), &self.share_mint),
                token_program: anchor_spl::token::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], lp)
    }

    fn buy(&mut self, trader: &Keypair, strike: u64, direction: u8, coverage: u64, duration: i64) -> Result<u64, String> {
        let id = self.config().cover_count;
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::BuyCover {
                strike,
                direction,
                coverage,
                duration_secs: duration,
                max_premium: coverage,
            }
            .data(),
            parachute::accounts::BuyCover {
                user: trader.pubkey(),
                config: self.config,
                usdc_mint: self.usdc_mint,
                vault: self.vault,
                user_usdc: self.ata(&trader.pubkey(), &self.usdc_mint),
                cover: cover_pda(id),
                trader_stats: trader_pda(&trader.pubkey()),
                token_program: anchor_spl::token::ID,
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], trader).map(|_| id)
    }

    fn stats(&self, owner: &Pubkey) -> TraderStats {
        let acc = self.svm.get_account(&trader_pda(owner)).unwrap();
        TraderStats::try_deserialize(&mut acc.data.as_slice()).unwrap()
    }

    fn fund(&mut self, user: &Keypair, usdc: u64) {
        let mut left = usdc;
        while left > 0 {
            let chunk = left.min(10_000 * USDC);
            let ix = Instruction::new_with_bytes(
                parachute::id(),
                &parachute::instruction::Faucet { amount: chunk }.data(),
                parachute::accounts::Faucet {
                    user: user.pubkey(),
                    config: self.config,
                    usdc_mint: self.usdc_mint,
                    user_usdc: self.ata(&user.pubkey(), &self.usdc_mint),
                    token_program: anchor_spl::token::ID,
                    associated_token_program: anchor_spl::associated_token::ID,
                    system_program: system_program::ID,
                }
                .to_account_metas(None),
            );
            self.send(&[ix], user).expect("faucet");
            left -= chunk;
        }
    }

    fn settle(&mut self, id: u64, cranker: &Keypair) -> Result<(), String> {
        let owner = self.cover(id).owner;
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::SettleCover {}.data(),
            parachute::accounts::SettleCover {
                cranker: cranker.pubkey(),
                config: self.config,
                usdc_mint: self.usdc_mint,
                vault: self.vault,
                cover: cover_pda(id),
                owner_usdc: self.ata(&owner, &self.usdc_mint),
                token_program: anchor_spl::token::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], cranker)
    }

    fn expire(&mut self, id: u64, cranker: &Keypair) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::ExpireCover {}.data(),
            parachute::accounts::ExpireCover { cranker: cranker.pubkey(), config: self.config, cover: cover_pda(id) }
                .to_account_metas(None),
        );
        self.send(&[ix], cranker)
    }
}

fn assert_err(res: Result<impl std::fmt::Debug, String>, needle: &str) {
    match res {
        Ok(v) => panic!("expected error containing {needle:?}, got Ok({v:?})"),
        Err(logs) => assert!(logs.contains(needle), "expected {needle:?} in logs: {logs}"),
    }
}

#[test]
fn long_is_liquidated_and_cover_pays_out() {
    let mut env = Env::new();
    env.push_price(200 * PRICE).unwrap();
    let lp = env.user(10_000 * USDC);
    env.deposit(&lp, 10_000 * USDC).unwrap();
    let trader = env.user(500 * USDC);

    // Long 10x at $200 with $1,000 margin, liquidation at $182: buy $1,000 of cover for 24h.
    let id = env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 86_400).unwrap();
    let cover = env.cover(id);
    let premium = cover.premium;
    println!("premium for $1,000 cover, 9% away, 24h: ${:.2}", premium as f64 / USDC as f64);
    assert!(premium > 30 * USDC && premium < 80 * USDC, "premium {premium}");
    assert_eq!(cover.status, STATUS_ACTIVE);
    assert_eq!(cover.owner, trader.pubkey());
    assert_eq!(env.usdc(&trader.pubkey()), 500 * USDC - premium);
    let cfg = env.config();
    assert_eq!(cfg.total_locked, 1_000 * USDC);
    assert_eq!(cfg.platform_fees, premium / 10);
    assert_eq!(env.balance(&env.vault), 10_000 * USDC + premium);

    // Price drops but not to the strike: cannot settle.
    env.set_time(T0 + 600);
    env.push_price(190 * PRICE).unwrap();
    let cranker = env.user(0);
    assert_err(env.settle(id, &cranker), "StrikeNotTouched");

    // Price touches $182: anyone can crank, the trader gets paid in full.
    env.set_time(T0 + 1_200);
    env.push_price(181_500_000).unwrap();
    env.settle(id, &cranker).unwrap();
    assert_eq!(env.cover(id).status, STATUS_PAID);
    assert_eq!(env.usdc(&trader.pubkey()), 500 * USDC - premium + 1_000 * USDC);
    assert_eq!(env.config().total_locked, 0);
    assert_eq!(env.balance(&env.vault), 10_000 * USDC + premium - 1_000 * USDC);

    // Cannot be paid twice.
    assert_err(env.settle(id, &cranker), "CoverNotActive");
}

#[test]
fn untouched_cover_expires_and_lp_keeps_premium() {
    let mut env = Env::new();
    env.push_price(200 * PRICE).unwrap();
    let lp = env.user(10_000 * USDC);
    env.deposit(&lp, 10_000 * USDC).unwrap();
    let shares = env.balance(&env.ata(&lp.pubkey(), &env.share_mint));
    assert_eq!(shares, 10_000 * USDC);

    // Short 10x at $200, liquidation at $218.
    let trader = env.user(500 * USDC);
    let id = env.buy(&trader, 218 * PRICE, DIRECTION_ABOVE, 1_000 * USDC, 3_600).unwrap();
    let premium = env.cover(id).premium;

    // While cover is active, LPs cannot pull locked funds.
    assert_err(env.withdraw(&lp, shares), "FundsLocked");

    // Too early to expire.
    let cranker = env.user(0);
    assert_err(env.expire(id, &cranker), "CoverNotExpired");

    // After expiry the price touching the strike no longer pays.
    env.set_time(T0 + 3_601);
    env.push_price(220 * PRICE).unwrap();
    assert_err(env.settle(id, &cranker), "CoverExpired");
    env.expire(id, &cranker).unwrap();
    assert_eq!(env.cover(id).status, STATUS_EXPIRED);
    assert_eq!(env.config().total_locked, 0);

    // LP withdraws everything: deposit plus 90% of the premium.
    env.withdraw(&lp, shares).unwrap();
    let fee = premium / 10;
    assert_eq!(env.usdc(&lp.pubkey()), 10_000 * USDC + premium - fee);
    assert_eq!(env.balance(&env.vault), fee);
}

#[test]
fn guards_reject_bad_requests() {
    let mut env = Env::new();
    let trader = env.user(5_000 * USDC);
    let lp = env.user(10_000 * USDC);

    // No price yet.
    assert_err(env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 86_400), "StalePrice");

    // Only the oracle authority can push prices.
    let mallory = env.user(0);
    assert_err(env.push_price_as(1, &mallory), "Unauthorized");

    env.push_price(200 * PRICE).unwrap();
    env.deposit(&lp, 10_000 * USDC).unwrap();

    // Strike on the wrong side of spot.
    assert_err(env.buy(&trader, 210 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 86_400), "InvalidStrike");
    assert_err(env.buy(&trader, 190 * PRICE, DIRECTION_ABOVE, 1_000 * USDC, 86_400), "InvalidStrike");
    // Duration out of range.
    assert_err(env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 60), "InvalidDuration");
    // Vault capacity: max 30% of $10k NAV can be locked.
    assert_err(env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 3_100 * USDC, 86_400), "VaultCapacity");
    env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 2_000 * USDC, 86_400).unwrap();
    assert_err(env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 1_100 * USDC, 86_400), "VaultCapacity");

    // Stale price blocks new cover.
    env.set_time(T0 + 600);
    assert_err(env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 100 * USDC, 86_400), "StalePrice");
}

#[test]
fn premium_rises_with_utilisation() {
    let mut env = Env::new();
    env.push_price(200 * PRICE).unwrap();
    let lp = env.user(10_000 * USDC);
    env.deposit(&lp, 10_000 * USDC).unwrap();
    let trader = env.user(5_000 * USDC);
    let a = env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 86_400).unwrap();
    let b = env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 86_400).unwrap();
    assert!(env.cover(b).premium > env.cover(a).premium);
}

#[test]
fn platform_fee_falls_with_trader_volume() {
    let mut env = Env::new();
    env.push_price(200 * PRICE).unwrap();
    let lp = env.user(0);
    env.fund(&lp, 400_000 * USDC); // capacity: 30% of $400k = $120k
    env.deposit(&lp, 400_000 * USDC).unwrap();
    let whale = env.user(0);
    env.fund(&whale, 30_000 * USDC);

    // Fee charged on a purchase = change in accrued platform fees.
    let mut buy = |env: &mut Env, coverage: u64| {
        let before = env.config().platform_fees;
        let id = env.buy(&whale, 182 * PRICE, DIRECTION_BELOW, coverage * USDC, 86_400).unwrap();
        let premium = env.cover(id).premium;
        (premium, env.config().platform_fees - before)
    };

    // Lifetime volume $0 -> 10% tier.
    let (p1, f1) = buy(&mut env, 9_000);
    assert_eq!(f1, p1 * 1_000 / 10_000);
    // Lifetime $9k (still under $10k) -> 10%.
    let (p2, f2) = buy(&mut env, 2_000);
    assert_eq!(f2, p2 * 1_000 / 10_000);
    // Lifetime $11k -> 7.5%.
    let (p3, f3) = buy(&mut env, 90_000);
    assert_eq!(f3, p3 * 750 / 10_000);
    // Lifetime $101k -> 5%.
    let (p4, f4) = buy(&mut env, 1_000);
    assert_eq!(f4, p4 * 500 / 10_000);

    let stats = env.stats(&whale.pubkey());
    assert_eq!(stats.owner, whale.pubkey());
    assert_eq!(stats.total_coverage, 102_000 * USDC);
    assert_eq!(stats.covers_bought, 4);

    // A new wallet starts back at the full rate.
    let minnow = env.user(1_000 * USDC);
    let before = env.config().platform_fees;
    let id = env.buy(&minnow, 182 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 86_400).unwrap();
    let pm = env.cover(id).premium;
    assert_eq!(env.config().platform_fees - before, pm * 1_000 / 10_000);
}

// ------------------------------------------------------------ Pyth settlement

const PYTH_ACCOUNT: Pubkey = anchor_lang::prelude::pubkey!("7UVimffxr9ow1uXYxsr4LHAcV58mLzhmwaeKvJ1pjLiE");

fn pyth_data(price_micro: u64, conf_micro: u64, publish_time: i64, full: bool, feed: [u8; 32]) -> Vec<u8> {
    let mut d = parachute::pyth::PRICE_UPDATE_V2_DISCRIMINATOR.to_vec();
    d.extend_from_slice(&[0u8; 32]);
    if full { d.push(1) } else { d.extend_from_slice(&[0, 5]) }
    d.extend_from_slice(&feed);
    d.extend_from_slice(&((price_micro * 100) as i64).to_le_bytes()); // expo -8
    d.extend_from_slice(&(conf_micro * 100).to_le_bytes());
    d.extend_from_slice(&(-8i32).to_le_bytes());
    d.extend_from_slice(&publish_time.to_le_bytes());
    d.extend_from_slice(&[0u8; 40]);
    d
}

impl Env {
    fn set_pyth(&mut self, owner: Pubkey, data: Vec<u8>) {
        self.svm
            .set_account(
                PYTH_ACCOUNT,
                solana_account::Account { lamports: 10_000_000, data, owner, executable: false, rent_epoch: 0 },
            )
            .unwrap();
    }

    fn settle_pyth(&mut self, id: u64, cranker: &Keypair) -> Result<(), String> {
        let owner = self.cover(id).owner;
        let ix = Instruction::new_with_bytes(
            parachute::id(),
            &parachute::instruction::SettleCoverPyth {}.data(),
            parachute::accounts::SettleCoverPyth {
                cranker: cranker.pubkey(),
                config: self.config,
                usdc_mint: self.usdc_mint,
                vault: self.vault,
                cover: cover_pda(id),
                owner_usdc: self.ata(&owner, &self.usdc_mint),
                price_update: PYTH_ACCOUNT,
                token_program: anchor_spl::token::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], cranker)
    }
}

#[test]
fn settles_from_pyth_account_without_trusting_the_keeper() {
    let mut env = Env::new();
    env.push_price(200 * PRICE).unwrap();
    let lp = env.user(10_000 * USDC);
    env.deposit(&lp, 10_000 * USDC).unwrap();
    let trader = env.user(500 * USDC);
    let id = env.buy(&trader, 182 * PRICE, DIRECTION_BELOW, 1_000 * USDC, 86_400).unwrap();
    let premium = env.cover(id).premium;
    let cranker = env.user(0);
    let receiver = parachute::pyth::RECEIVER_PROGRAM;
    let feed = parachute::pyth::SOL_USD_FEED_ID;
    let t = T0 + 600;
    env.set_time(t);

    // Pyth above the strike: not touched.
    env.set_pyth(receiver, pyth_data(190 * PRICE, 50_000, t, true, feed));
    assert_err(env.settle_pyth(id, &cranker), "StrikeNotTouched");

    // A look-alike account not owned by the Pyth receiver is rejected.
    env.set_pyth(system_program::ID, pyth_data(150 * PRICE, 50_000, t, true, feed));
    assert_err(env.settle_pyth(id, &cranker), "InvalidPythAccount");
    // Wrong feed, partial verification: rejected.
    env.set_pyth(receiver, pyth_data(150 * PRICE, 50_000, t, true, [9u8; 32]));
    assert_err(env.settle_pyth(id, &cranker), "InvalidPythAccount");
    env.set_pyth(receiver, pyth_data(150 * PRICE, 50_000, t, false, feed));
    assert_err(env.settle_pyth(id, &cranker), "InvalidPythAccount");
    // Stale update (older than 120s), or published before the cover existed.
    env.set_pyth(receiver, pyth_data(150 * PRICE, 50_000, t - 200, true, feed));
    assert_err(env.settle_pyth(id, &cranker), "StalePrice");
    // Too uncertain: confidence wider than 2% of price.
    env.set_pyth(receiver, pyth_data(150 * PRICE, 4 * PRICE, t, true, feed));
    assert_err(env.settle_pyth(id, &cranker), "PriceUncertain");

    // The keeper's pushed price is irrelevant: it still says $200.
    assert_eq!(env.config().price, 200 * PRICE);
    env.set_pyth(receiver, pyth_data(181 * PRICE, 50_000, t, true, feed));
    env.settle_pyth(id, &cranker).unwrap();
    assert_eq!(env.cover(id).status, STATUS_PAID);
    assert_eq!(env.usdc(&trader.pubkey()), 500 * USDC - premium + 1_000 * USDC);
    assert_eq!(env.config().total_locked, 0);
    assert_err(env.settle_pyth(id, &cranker), "CoverNotActive");
}
