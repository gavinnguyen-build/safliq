//! LiteSVM tests of SPEC 8.7. After every scenario the invariants of
//! CLAUDE.md are checked: locked = sum of Active coverage, vault balance >=
//! locked + rake_balance, escrow balance >= escrow_owed (= open stakes plus
//! unclaimed payouts, recomputed here from the bets).

use {
    anchor_lang::{
        prelude::{Clock, Pubkey},
        solana_program::{instruction::Instruction, system_program},
        AccountDeserialize, InstructionData, ToAccountMetas,
    },
    anchor_spl::associated_token::get_associated_token_address,
    litesvm::LiteSVM,
    safliq::{
        math, Bet, Cover, Market, Round, VaultState, DLMM_PROGRAM, EXPIRY_GRID, FAUCET_MAX, POSITION_V2_DISC, ROUND_GRID, ROUND_NO_WINNER,
        ROUND_OPEN, ROUND_PHASE, ROUND_SETTLED, ROUND_VOID, ROUND_VOID_AFTER, STATUS_ACTIVE, STATUS_EXPIRED, STATUS_PAID, STATUS_VOID, TENORS,
        TIER_CORE, TIER_EMERGING, TIER_ESTABLISHED, TIER_NEW, USDC,
    },
    solana_account::Account,
    solana_keypair::Keypair,
    solana_message::{Message, VersionedMessage},
    solana_signer::Signer,
    solana_transaction::versioned::VersionedTransaction,
};

const T0: i64 = 1_797_001_200; // on the 900 s grid
const ENTRY: u64 = 1500;

fn vector_curve() -> [u32; 16] {
    let mut c = [0u32; 16];
    for (j, v) in c.iter_mut().enumerate() {
        *v = (j as u64 * 1_000_000 / 15) as u32;
    }
    c
}

fn pda(seeds: &[&[u8]]) -> Pubkey {
    Pubkey::find_program_address(seeds, &safliq::id()).0
}

struct Env {
    svm: LiteSVM,
    admin: Keypair,
    oracle: Keypair,
    quoter: Keypair,
    bot: Keypair,
    vs: Pubkey,
    usdc: Pubkey,
    shares: Pubkey,
    vault: Pubkey,
    escrow: Pubkey,
    treasury: Pubkey,
    covers: Vec<u64>,
    bets: Vec<Pubkey>,
}

impl Env {
    fn new() -> Self {
        let mut svm = LiteSVM::new();
        let bytes = include_bytes!(concat!(env!("CARGO_TARGET_TMPDIR"), "/../deploy/safliq.so"));
        svm.add_program(safliq::id(), bytes).unwrap();
        let (admin, oracle, quoter, bot) = (Keypair::new(), Keypair::new(), Keypair::new(), Keypair::new());
        for k in [&admin, &oracle, &quoter, &bot] {
            svm.airdrop(&k.pubkey(), 10_000_000_000).unwrap();
        }
        let mut e = Env {
            svm,
            admin,
            oracle,
            quoter,
            bot,
            vs: pda(&[b"vault_state"]),
            usdc: pda(&[b"usdc_mint"]),
            shares: pda(&[b"share_mint"]),
            vault: pda(&[b"vault"]),
            escrow: pda(&[b"escrow"]),
            treasury: pda(&[b"treasury"]),
            covers: vec![],
            bets: vec![],
        };
        e.set_time(T0);
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::Initialize {
                oracle: e.oracle.pubkey(),
                quoter: e.quoter.pubkey(),
                bot: e.bot.pubkey(),
                per_market_cap_bps: 1_000,
            }
            .data(),
            safliq::accounts::Initialize {
                admin: e.admin.pubkey(),
                vault_state: e.vs,
                usdc_mint: e.usdc,
                share_mint: e.shares,
                vault: e.vault,
                escrow: e.escrow,
                treasury: e.treasury,
                token_program: anchor_spl::token::ID,
                system_program: system_program::ID,
                rent: anchor_lang::prelude::rent::ID,
            }
            .to_account_metas(None),
        );
        let a = e.admin.insecure_clone();
        e.send(&[ix], &[&a]).expect("initialize");
        e
    }

    fn set_time(&mut self, ts: i64) {
        let mut clock: Clock = self.svm.get_sysvar();
        clock.unix_timestamp = ts;
        self.svm.set_sysvar(&clock);
    }
    fn now(&self) -> i64 {
        self.svm.get_sysvar::<Clock>().unix_timestamp
    }

    fn send(&mut self, ixs: &[Instruction], signers: &[&Keypair]) -> Result<(), String> {
        let bh = self.svm.latest_blockhash();
        let msg = Message::new_with_blockhash(ixs, Some(&signers[0].pubkey()), &bh);
        let tx = VersionedTransaction::try_new(VersionedMessage::Legacy(msg), signers).map_err(|e| e.to_string())?;
        let res = self.svm.send_transaction(tx).map(|_| ()).map_err(|e| format!("{:?}", e.meta.logs));
        self.svm.expire_blockhash();
        res
    }

    fn ata(&self, owner: &Pubkey, mint: &Pubkey) -> Pubkey {
        get_associated_token_address(owner, mint)
    }
    fn bal(&self, ta: &Pubkey) -> u64 {
        self.svm.get_account(ta).map(|a| u64::from_le_bytes(a.data[64..72].try_into().unwrap())).unwrap_or(0)
    }
    fn usdc_of(&self, owner: &Pubkey) -> u64 {
        self.bal(&self.ata(owner, &self.usdc))
    }

    fn state(&self) -> VaultState {
        let a = self.svm.get_account(&self.vs).unwrap();
        VaultState::try_deserialize(&mut a.data.as_slice()).unwrap()
    }
    fn get<T: AccountDeserialize>(&self, k: &Pubkey) -> T {
        let a = self.svm.get_account(k).unwrap();
        T::try_deserialize(&mut a.data.as_slice()).unwrap()
    }

    fn fund(&mut self, kp: &Keypair, amount: u64) {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::Faucet { amount }.data(),
            safliq::accounts::Faucet {
                user: kp.pubkey(),
                vault_state: self.vs,
                usdc_mint: self.usdc,
                user_usdc: self.ata(&kp.pubkey(), &self.usdc),
                token_program: anchor_spl::token::ID,
                associated_token_program: anchor_spl::associated_token::ID,
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], &[kp]).expect("faucet");
    }

    fn user(&mut self, usdc: u64) -> Keypair {
        let kp = Keypair::new();
        self.svm.airdrop(&kp.pubkey(), 1_000_000_000).unwrap();
        let mut left = usdc;
        while left > 0 {
            let n = left.min(FAUCET_MAX);
            self.fund(&kp, n);
            left -= n;
        }
        if usdc == 0 {
            self.fund(&kp, 1);
        }
        kp
    }

    fn deposit(&mut self, lp: &Keypair, amount: u64) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::Deposit { amount }.data(),
            safliq::accounts::Deposit {
                user: lp.pubkey(),
                vault_state: self.vs,
                usdc_mint: self.usdc,
                share_mint: self.shares,
                vault: self.vault,
                user_usdc: self.ata(&lp.pubkey(), &self.usdc),
                user_shares: self.ata(&lp.pubkey(), &self.shares),
                token_program: anchor_spl::token::ID,
                associated_token_program: anchor_spl::associated_token::ID,
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], &[lp])
    }

    fn withdraw(&mut self, lp: &Keypair, shares: u64) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::Withdraw { shares }.data(),
            safliq::accounts::Withdraw {
                user: lp.pubkey(),
                vault_state: self.vs,
                usdc_mint: self.usdc,
                share_mint: self.shares,
                vault: self.vault,
                user_usdc: self.ata(&lp.pubkey(), &self.usdc),
                user_shares: self.ata(&lp.pubkey(), &self.shares),
                token_program: anchor_spl::token::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], &[lp])
    }

    /// Underwriter with `amount` in the vault.
    fn seeded(amount: u64) -> Self {
        let mut e = Env::new();
        let lp = e.user(amount);
        e.deposit(&lp, amount).expect("deposit");
        e
    }

    fn market(&mut self, tier: u8, max_tenor: u32, max_coverage: u64) -> (Pubkey, Pubkey) {
        let pool = Pubkey::new_unique();
        let lb = Pubkey::new_unique();
        let m = pda(&[b"market", pool.as_ref()]);
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::InitMarket {
                mainnet_pool: pool,
                lb_pair: lb,
                token_mint: Pubkey::new_unique(),
                tier,
                max_tenor_secs: max_tenor,
                max_coverage,
                replay: false,
            }
            .data(),
            safliq::accounts::InitMarket { admin: self.admin.pubkey(), vault_state: self.vs, market: m, system_program: system_program::ID }
                .to_account_metas(None),
        );
        let a = self.admin.insecure_clone();
        self.send(&[ix], &[&a]).expect("init_market");
        (m, lb)
    }

    fn init_market_raw(&mut self, tier: u8, max_tenor: u32) -> Result<(), String> {
        let pool = Pubkey::new_unique();
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::InitMarket {
                mainnet_pool: pool,
                lb_pair: Pubkey::new_unique(),
                token_mint: Pubkey::new_unique(),
                tier,
                max_tenor_secs: max_tenor,
                max_coverage: 0,
                replay: false,
            }
            .data(),
            safliq::accounts::InitMarket {
                admin: self.admin.pubkey(),
                vault_state: self.vs,
                market: pda(&[b"market", pool.as_ref()]),
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        let a = self.admin.insecure_clone();
        self.send(&[ix], &[&a])
    }

    /// A fake DLMM PositionV2 account on `lb_pair` owned by `owner`.
    fn position(&mut self, lb_pair: &Pubkey, owner: &Pubkey) -> Pubkey {
        let k = Pubkey::new_unique();
        let mut data = vec![0u8; 8 + 32 + 32 + 16 * 70];
        data[..8].copy_from_slice(&POSITION_V2_DISC);
        data[8..40].copy_from_slice(lb_pair.as_ref());
        data[40..72].copy_from_slice(owner.as_ref());
        self.svm
            .set_account(k, Account { lamports: 1_000_000_000, data, owner: DLMM_PROGRAM, executable: false, rent_epoch: 0 })
            .unwrap();
        k
    }

    #[allow(clippy::too_many_arguments)]
    fn buy_full(
        &mut self,
        user: &Keypair,
        market: Pubkey,
        position: Pubkey,
        c_bps: u16,
        tenor: u32,
        v0: u64,
        curve: [u32; 16],
        premium: u64,
        subsidy: u64,
        sign_quoter: bool,
    ) -> Result<u64, String> {
        let id = self.state().cover_count;
        let expiry = (self.now() + tenor as i64) / EXPIRY_GRID * EXPIRY_GRID;
        let quoter = if sign_quoter { self.quoter.insecure_clone() } else { Keypair::new() };
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::BuyCover {
                c_bps,
                tenor_secs: tenor,
                v0,
                v_curve: curve,
                entry_price: ENTRY,
                expiry_ts: expiry,
                premium,
                subsidy,
            }
            .data(),
            safliq::accounts::BuyCover {
                user: user.pubkey(),
                quoter: quoter.pubkey(),
                vault_state: self.vs,
                market,
                position,
                vault: self.vault,
                treasury: self.treasury,
                user_usdc: self.ata(&user.pubkey(), &self.usdc),
                cover: pda(&[b"cover", &id.to_le_bytes()]),
                token_program: anchor_spl::token::ID,
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], &[user, &quoter])?;
        self.covers.push(id);
        Ok(id)
    }

    fn post_settle(&mut self, market: Pubkey, expiry: i64, price: u64) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::PostSettlementPrice { expiry_ts: expiry, price }.data(),
            safliq::accounts::PostSettlementPrice {
                oracle: self.oracle.pubkey(),
                vault_state: self.vs,
                market,
                settlement: pda(&[b"settle", market.as_ref(), &expiry.to_le_bytes()]),
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        let o = self.oracle.insecure_clone();
        self.send(&[ix], &[&o])
    }

    fn settle_cover(&mut self, id: u64) -> Result<(), String> {
        let c: Cover = self.get(&pda(&[b"cover", &id.to_le_bytes()]));
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::SettleCover {}.data(),
            safliq::accounts::SettleCover {
                cranker: self.oracle.pubkey(),
                vault_state: self.vs,
                market: c.market,
                settlement: pda(&[b"settle", c.market.as_ref(), &c.expiry_ts.to_le_bytes()]),
                cover: pda(&[b"cover", &id.to_le_bytes()]),
                position: c.position,
                vault: self.vault,
                owner_usdc: self.ata(&c.owner, &self.usdc),
                token_program: anchor_spl::token::ID,
            }
            .to_account_metas(None),
        );
        let o = self.oracle.insecure_clone();
        self.send(&[ix], &[&o])
    }

    fn cover(&self, id: u64) -> Cover {
        self.get(&pda(&[b"cover", &id.to_le_bytes()]))
    }

    // ---- predict
    fn round(&mut self, mint: Pubkey, open: i64) -> Pubkey {
        let r = pda(&[b"round", mint.as_ref(), &open.to_le_bytes()]);
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::InitRound { token_mint: mint, open_ts: open, edges: [90, 95, 98, 100, 102, 105, 110] }.data(),
            safliq::accounts::InitRound { oracle: self.oracle.pubkey(), vault_state: self.vs, round: r, system_program: system_program::ID }
                .to_account_metas(None),
        );
        let o = self.oracle.insecure_clone();
        self.send(&[ix], &[&o]).expect("init_round");
        r
    }

    fn bet(&mut self, user: &Keypair, round: Pubkey, range: u8, amount: u64) -> Result<(), String> {
        let bet = pda(&[b"bet", round.as_ref(), user.pubkey().as_ref(), &[range]]);
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::PlaceBet { range, amount }.data(),
            safliq::accounts::PlaceBet {
                user: user.pubkey(),
                vault_state: self.vs,
                round,
                bet,
                escrow: self.escrow,
                user_usdc: self.ata(&user.pubkey(), &self.usdc),
                token_program: anchor_spl::token::ID,
                system_program: system_program::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], &[user])?;
        if !self.bets.contains(&bet) {
            self.bets.push(bet);
        }
        Ok(())
    }

    fn post_round(&mut self, round: Pubkey, price: u64) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::PostRoundPrice { price }.data(),
            safliq::accounts::PostRoundPrice { oracle: self.oracle.pubkey(), vault_state: self.vs, round }.to_account_metas(None),
        );
        let o = self.oracle.insecure_clone();
        self.send(&[ix], &[&o])
    }

    fn settle_round(&mut self, round: Pubkey) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::SettleRound {}.data(),
            safliq::accounts::SettleRound {
                cranker: self.oracle.pubkey(),
                vault_state: self.vs,
                round,
                escrow: self.escrow,
                vault: self.vault,
                token_program: anchor_spl::token::ID,
            }
            .to_account_metas(None),
        );
        let o = self.oracle.insecure_clone();
        self.send(&[ix], &[&o])
    }

    fn claim(&mut self, user: &Keypair, round: Pubkey, range: u8) -> Result<(), String> {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::Claim {}.data(),
            safliq::accounts::Claim {
                owner: user.pubkey(),
                vault_state: self.vs,
                round,
                bet: pda(&[b"bet", round.as_ref(), user.pubkey().as_ref(), &[range]]),
                escrow: self.escrow,
                vault: self.vault,
                owner_usdc: self.ata(&user.pubkey(), &self.usdc),
                token_program: anchor_spl::token::ID,
            }
            .to_account_metas(None),
        );
        self.send(&[ix], &[user])
    }

    /// CLAUDE.md invariant 1, checked from account state.
    fn check_invariants(&self) {
        let s = self.state();
        let mut active = 0u64;
        for id in &self.covers {
            let c = self.cover(*id);
            if c.status == STATUS_ACTIVE {
                active += c.coverage;
            }
        }
        assert_eq!(s.locked, active, "locked == sum of Active coverage");
        assert!(self.bal(&self.vault) >= s.locked + s.rake_balance, "vault >= locked + rake");
        // Escrow owed recomputed from bets and rounds.
        let mut owed = 0u64;
        for b in &self.bets {
            let bet: Bet = self.get(b);
            if bet.claimed {
                continue;
            }
            let r: Round = self.get(&bet.round);
            owed += match r.status {
                ROUND_OPEN | ROUND_NO_WINNER | ROUND_VOID => bet.amount,
                _ if bet.range == r.winner => bet.amount + math::winner_share(r.losing, bet.amount, r.winning).unwrap(),
                _ => 0,
            };
        }
        assert!(self.bal(&self.escrow) >= owed, "escrow {} >= owed {}", self.bal(&self.escrow), owed);
        assert!(s.escrow_owed >= owed && self.bal(&self.escrow) >= s.escrow_owed, "escrow_owed tracks the bets");
    }
}

fn assert_err(res: Result<impl std::fmt::Debug, String>, needle: &str) {
    match res {
        Ok(v) => panic!("expected error containing {needle:?}, got Ok({v:?})"),
        Err(e) => assert!(e.contains(needle), "expected {needle:?} in {e}"),
    }
}

const V0: u64 = 1_000 * USDC;

#[test]
fn proportional_payout_at_vector_prices() {
    // Vector file: curve j/15, coverage 300 USDC (c = 30% of V0 = 1000), entry 1500.
    let cases: [(u64, u64); 6] = [(1500, 0), (2000, 0), (750, 150_000_300), (700, 160_000_200), (1, 299_800_200), (0, 300_000_000)];
    let mut e = Env::seeded(50_000 * USDC);
    let (m, lb) = e.market(TIER_ESTABLISHED, 43_200, 0);
    let user = e.user(10_000 * USDC);
    let mut prices = cases.to_vec();
    prices.push((700, 5_333_340)); // c = 1%
    for (i, (price, want)) in prices.iter().enumerate() {
        let pos = e.position(&lb, &user.pubkey());
        let c_bps = if i == 6 { 100 } else { 3_000 };
        let id = e.buy_full(&user, m, pos, c_bps, 3_600, V0, vector_curve(), 5 * USDC, 0, true).expect("buy");
        e.check_invariants();
        let c = e.cover(id);
        assert_eq!(c.coverage, if i == 6 { 10 * USDC } else { 300 * USDC });
        // Settling before expiry fails: no price can be posted yet.
        assert_err(e.post_settle(m, c.expiry_ts, *price), "TooEarly");
        assert!(e.settle_cover(id).is_err());
        let t = e.now();
        e.set_time(c.expiry_ts);
        e.post_settle(m, c.expiry_ts, *price).expect("post");
        let before = e.usdc_of(&user.pubkey());
        e.settle_cover(id).expect("settle");
        assert_eq!(e.usdc_of(&user.pubkey()) - before, *want, "price {price}");
        let c = e.cover(id);
        assert_eq!(c.status, if *want > 0 { STATUS_PAID } else { STATUS_EXPIRED });
        // Settling twice fails.
        assert!(e.settle_cover(id).is_err());
        e.check_invariants();
        let _ = t;
    }
    assert_eq!(e.state().locked, 0);
}

#[test]
fn buy_cover_guards() {
    let mut e = Env::seeded(50_000 * USDC);
    let user = e.user(10_000 * USDC);
    // Tier max tenor, one case per tier: a tenor above the tier's maximum is
    // refused at market setup, and above the market's tenor at purchase.
    for (tier, max) in [(TIER_NEW, 3_600u32), (TIER_EMERGING, 21_600), (TIER_ESTABLISHED, 43_200), (TIER_CORE, 86_400)] {
        if let Some(over) = TENORS.iter().find(|t| **t > max) {
            assert_err(e.init_market_raw(tier, *over), "TenorTooLong");
        }
        let (m, lb) = e.market(tier, max, 0);
        let pos = e.position(&lb, &user.pubkey());
        if let Some(over) = TENORS.iter().find(|t| **t > max) {
            assert_err(e.buy_full(&user, m, pos, 3_000, *over, V0, vector_curve(), USDC, 0, true), "TenorTooLong");
        }
        e.buy_full(&user, m, pos, 3_000, max, V0, vector_curve(), USDC, 0, true).expect("at the cap");
    }
    // A market with no validated tenor sells no cover.
    let (m0, lb0) = e.market(TIER_EMERGING, 0, 0);
    let p0 = e.position(&lb0, &user.pubkey());
    assert_err(e.buy_full(&user, m0, p0, 3_000, 3_600, V0, vector_curve(), USDC, 0, true), "TenorTooLong");

    let (m, lb) = e.market(TIER_ESTABLISHED, 43_200, 0);
    let pos = e.position(&lb, &user.pubkey());
    // Outside 1-30%.
    assert_err(e.buy_full(&user, m, pos, 99, 3_600, V0, vector_curve(), USDC, 0, true), "InvalidCoverShare");
    assert_err(e.buy_full(&user, m, pos, 3_001, 3_600, V0, vector_curve(), USDC, 0, true), "InvalidCoverShare");
    // Bad curves.
    let mut bad = vector_curve();
    bad[7] = bad[6] - 1;
    assert_err(e.buy_full(&user, m, pos, 3_000, 3_600, V0, bad, USDC, 0, true), "InvalidCurve");
    let mut bad = vector_curve();
    bad[15] = 999_999;
    assert_err(e.buy_full(&user, m, pos, 3_000, 3_600, V0, bad, USDC, 0, true), "InvalidCurve");
    // Without the quoter.
    assert_err(e.buy_full(&user, m, pos, 3_000, 3_600, V0, vector_curve(), USDC, 0, false), "Unauthorized");
    // Wrong position: another user's, or another pool's.
    let other = e.position(&lb, &Pubkey::new_unique());
    assert_err(e.buy_full(&user, m, other, 3_000, 3_600, V0, vector_curve(), USDC, 0, true), "InvalidPosition");
    let wrong_pool = e.position(&Pubkey::new_unique(), &user.pubkey());
    assert_err(e.buy_full(&user, m, wrong_pool, 3_000, 3_600, V0, vector_curve(), USDC, 0, true), "InvalidPosition");
    // Market cap: 10% of NAV = 5,000 per market -> coverage 3,000 + 3,000 fails.
    let big = 10_000 * USDC;
    e.buy_full(&user, m, pos, 3_000, 3_600, big, vector_curve(), USDC, 0, true).expect("3,000 coverage");
    assert_err(e.buy_full(&user, m, pos, 3_000, 3_600, big, vector_curve(), USDC, 0, true), "MarketCapacity");
    // Total cap: 30% of NAV (~15,000): fill other markets until it binds.
    let mut hit = false;
    for _ in 0..8 {
        let (mx, lbx) = e.market(TIER_ESTABLISHED, 43_200, 0);
        let px = e.position(&lbx, &user.pubkey());
        match e.buy_full(&user, mx, px, 3_000, 3_600, 15_000 * USDC, vector_curve(), USDC, 0, true) {
            Ok(_) => {}
            Err(err) => {
                assert!(err.contains("VaultCapacity"), "{err}");
                hit = true;
                break;
            }
        }
    }
    assert!(hit, "total cap never bound");
    // Per-market coverage cap ($100 for thin-sample tiers).
    let (mc, lbc) = e.market(TIER_ESTABLISHED, 43_200, 100 * USDC);
    let pc = e.position(&lbc, &user.pubkey());
    assert_err(e.buy_full(&user, mc, pc, 3_000, 3_600, 400 * USDC, vector_curve(), USDC, 0, true), "MarketCapacity");
    e.buy_full(&user, mc, pc, 3_000, 3_600, 300 * USDC, vector_curve(), USDC, 0, true).expect("90 <= 100");
    e.check_invariants();
}

#[test]
fn subsidy_draws_only_on_rake() {
    let mut e = Env::seeded(50_000 * USDC);
    let user = e.user(10_000 * USDC);
    let (m, lb) = e.market(TIER_ESTABLISHED, 43_200, 0);
    let pos = e.position(&lb, &user.pubkey());
    // Zero rake: only subsidy 0 succeeds.
    assert_err(e.buy_full(&user, m, pos, 3_000, 3_600, V0, vector_curve(), USDC, 1, true), "SubsidyTooLarge");
    let nav0 = e.bal(&e.vault) - e.state().rake_balance;
    e.buy_full(&user, m, pos, 3_000, 3_600, V0, vector_curve(), 10 * USDC, 0, true).expect("no subsidy");
    let nav1 = e.bal(&e.vault) - e.state().rake_balance;
    assert_eq!(nav1 - nav0, 9 * USDC, "NAV grows by the net premium (90%)");
    assert_eq!(e.bal(&e.treasury), USDC, "10% to the treasury");

    // Build a rake balance from a Predict round: L = 100 -> rake 20.
    let mint = Pubkey::new_unique();
    let r = e.round(mint, T0);
    let (a, b) = (e.user(1_000 * USDC), e.user(1_000 * USDC));
    e.bet(&a, r, 3, 100 * USDC).unwrap();
    e.bet(&b, r, 4, 100 * USDC).unwrap();
    e.set_time(T0 + 2 * ROUND_PHASE);
    e.post_round(r, 101).unwrap(); // range 4: 100 <= P < 102
    e.settle_round(r).unwrap();
    assert_eq!(e.state().rake_balance, 20 * USDC);
    // subsidy > rake fails; subsidy <= rake moves it into NAV.
    assert_err(e.buy_full(&user, m, pos, 3_000, 3_600, V0, vector_curve(), USDC, 20 * USDC + 1, true), "SubsidyTooLarge");
    let nav0 = e.bal(&e.vault) - e.state().rake_balance;
    e.buy_full(&user, m, pos, 3_000, 3_600, V0, vector_curve(), 10 * USDC, 5 * USDC, true).expect("subsidized");
    let s = e.state();
    assert_eq!(s.rake_balance, 15 * USDC);
    let nav1 = e.bal(&e.vault) - s.rake_balance;
    // Underwriter NAV: + net premium + the subsidy (which pays part of the premium); principal untouched.
    assert_eq!(nav1 - nav0, 9 * USDC + 5 * USDC);
    // sweep_rake moves rake into NAV, never more than the balance.
    let sweep = |e: &mut Env, amount: u64| {
        let ix = Instruction::new_with_bytes(
            safliq::id(),
            &safliq::instruction::SweepRake { amount }.data(),
            safliq::accounts::AdminVault { admin: e.admin.pubkey(), vault_state: e.vs }.to_account_metas(None),
        );
        let a = e.admin.insecure_clone();
        e.send(&[ix], &[&a])
    };
    assert_err(sweep(&mut e, 15 * USDC + 1), "InvalidAmount");
    sweep(&mut e, 5 * USDC).unwrap();
    assert_eq!(e.state().rake_balance, 10 * USDC);
    e.check_invariants();
}

#[test]
fn rounds_split_refund_void_and_guards() {
    let mut e = Env::seeded(10_000 * USDC);
    let mint = Pubkey::new_unique();
    let r = e.round(mint, T0);
    let w1 = e.user(1_000 * USDC);
    let w2 = e.user(1_000 * USDC);
    let l1 = e.user(1_000 * USDC);
    let bot = e.bot.insecure_clone();
    e.fund(&bot, 1_000 * USDC);
    // Winners 300 and 100 on range 4 (one in two bets), losers 1,000 elsewhere.
    e.bet(&w1, r, 4, 200 * USDC).unwrap();
    e.bet(&w1, r, 4, 100 * USDC).unwrap();
    e.bet(&w2, r, 4, 100 * USDC).unwrap();
    e.bet(&l1, r, 0, 600 * USDC).unwrap();
    e.bet(&bot, r, 7, 400 * USDC).unwrap();
    assert_err(e.bet(&l1, r, 8, 10 * USDC), "InvalidRange");
    assert_err(e.bet(&l1, r, 1, USDC - 1), "InvalidAmount");
    let bb: Bet = e.get(&pda(&[b"bet", r.as_ref(), bot.pubkey().as_ref(), &[7]]));
    assert!(bb.bot, "bot bet tagged");
    e.check_invariants();
    // No bet once the measurement window opens.
    e.set_time(T0 + ROUND_PHASE);
    assert_err(e.bet(&l1, r, 1, 10 * USDC), "RoundClosed");
    // No price before close; settle before close fails.
    assert_err(e.post_round(r, 101), "TooEarly");
    assert_err(e.settle_round(r), "TooEarly");
    e.set_time(T0 + 2 * ROUND_PHASE);
    e.post_round(r, 101).unwrap();
    assert_err(e.post_round(r, 101), "AlreadyPosted");
    e.settle_round(r).unwrap();
    assert_err(e.settle_round(r), "AlreadySettled");
    let rr: Round = e.get(&r);
    assert_eq!((rr.status, rr.winner, rr.losing, rr.winning), (ROUND_SETTLED, 4, 1_000 * USDC, 400 * USDC));
    assert_eq!(e.state().rake_balance, 200 * USDC, "rake 20% of L");
    e.check_invariants();
    // Shared vector: 300 -> 900, 100 -> 300.
    let b1 = e.usdc_of(&w1.pubkey());
    e.claim(&w1, r, 4).unwrap();
    assert_eq!(e.usdc_of(&w1.pubkey()) - b1, 900 * USDC);
    assert_err(e.claim(&w1, r, 4), "AlreadyClaimed");
    assert_err(e.claim(&l1, r, 0), "NothingToClaim");
    let b2 = e.usdc_of(&w2.pubkey());
    e.claim(&w2, r, 4).unwrap();
    assert_eq!(e.usdc_of(&w2.pubkey()) - b2, 300 * USDC);
    assert_eq!(e.bal(&e.escrow), 0);
    e.check_invariants();

    // Dust goes to the rake: 3 winners of 1 USDC (+1 micro) against L = 10.
    let r2 = e.round(mint, T0 + ROUND_GRID * 4);
    e.set_time(T0 + ROUND_GRID * 4);
    let ws: Vec<Keypair> = (0..3).map(|_| e.user(100 * USDC)).collect();
    for w in &ws {
        e.bet(w, r2, 2, USDC).unwrap();
    }
    e.bet(&l1, r2, 6, 10 * USDC + 1).unwrap();
    e.set_time(T0 + ROUND_GRID * 4 + 2 * ROUND_PHASE);
    e.post_round(r2, 96).unwrap(); // 95 <= 96 < 98: range 2
    let rake0 = e.state().rake_balance;
    e.settle_round(r2).unwrap();
    for w in &ws {
        e.claim(w, r2, 2).unwrap();
        e.check_invariants();
    }
    let s = e.state();
    let l = 10 * USDC + 1;
    let share = math::winner_share(l, USDC, 3 * USDC).unwrap();
    assert_eq!(s.rake_balance - rake0, l - 3 * share, "rake = L - sum of winner shares (20% plus dust)");
    assert_eq!(e.bal(&e.escrow), 0);

    // No winner: full refund, rake 0.
    let r3 = e.round(mint, T0 + ROUND_GRID * 8);
    e.set_time(T0 + ROUND_GRID * 8);
    e.bet(&w1, r3, 0, 50 * USDC).unwrap();
    e.bet(&w2, r3, 1, 70 * USDC).unwrap();
    e.set_time(T0 + ROUND_GRID * 8 + 2 * ROUND_PHASE);
    e.post_round(r3, 200).unwrap(); // range 7: nobody
    let rake0 = e.state().rake_balance;
    e.settle_round(r3).unwrap();
    assert_eq!(e.get::<Round>(&r3).status, ROUND_NO_WINNER);
    assert_eq!(e.state().rake_balance, rake0);
    let b = e.usdc_of(&w2.pubkey());
    e.claim(&w2, r3, 1).unwrap();
    assert_eq!(e.usdc_of(&w2.pubkey()) - b, 70 * USDC);
    e.claim(&w1, r3, 0).unwrap();
    e.check_invariants();

    // Void: no price within 1 hour after close.
    let r4 = e.round(mint, T0 + ROUND_GRID * 12);
    e.set_time(T0 + ROUND_GRID * 12);
    e.bet(&w1, r4, 3, 40 * USDC).unwrap();
    e.set_time(T0 + ROUND_GRID * 12 + 2 * ROUND_PHASE + 100);
    assert_err(e.settle_round(r4), "TooEarly");
    e.set_time(T0 + ROUND_GRID * 12 + 2 * ROUND_PHASE + ROUND_VOID_AFTER);
    assert_err(e.post_round(r4, 100), "RoundVoid");
    e.settle_round(r4).unwrap();
    assert_eq!(e.get::<Round>(&r4).status, ROUND_VOID);
    let b = e.usdc_of(&w1.pubkey());
    e.claim(&w1, r4, 3).unwrap();
    assert_eq!(e.usdc_of(&w1.pubkey()) - b, 40 * USDC);
    assert_err(e.claim(&w1, r4, 3), "AlreadyClaimed");
    e.check_invariants();
}

#[test]
fn closed_position_voids_cover_and_frees_collateral() {
    let mut e = Env::seeded(50_000 * USDC);
    let user = e.user(10_000 * USDC);
    let (m, lb) = e.market(TIER_ESTABLISHED, 43_200, 0);
    let pos = e.position(&lb, &user.pubkey());
    let id = e.buy_full(&user, m, pos, 3_000, 3_600, V0, vector_curve(), 5 * USDC, 0, true).unwrap();
    assert_eq!(e.state().locked, 300 * USDC);
    // Close the position.
    e.svm.set_account(pos, Account { lamports: 0, data: vec![], owner: system_program::ID, executable: false, rent_epoch: 0 }).unwrap();
    let c = e.cover(id);
    e.set_time(c.expiry_ts);
    e.post_settle(m, c.expiry_ts, 0).unwrap();
    let before = e.usdc_of(&user.pubkey());
    e.settle_cover(id).unwrap();
    let c = e.cover(id);
    assert_eq!((c.status, c.payout), (STATUS_VOID, 0));
    assert_eq!(e.usdc_of(&user.pubkey()), before);
    assert_eq!(e.state().locked, 0);
    assert_eq!(e.get::<Market>(&m).locked, 0);
    e.check_invariants();
}

#[test]
fn withdraw_cannot_touch_locked() {
    let mut e = Env::new();
    let lp = e.user(10_000 * USDC);
    e.deposit(&lp, 10_000 * USDC).unwrap();
    let user = e.user(1_000 * USDC);
    let (m, lb) = e.market(TIER_ESTABLISHED, 43_200, 0);
    let pos = e.position(&lb, &user.pubkey());
    e.buy_full(&user, m, pos, 3_000, 3_600, 3_000 * USDC, vector_curve(), 10 * USDC, 0, true).unwrap(); // 900 locked
    let shares = e.bal(&e.ata(&lp.pubkey(), &e.shares));
    assert_err(e.withdraw(&lp, shares), "FundsLocked");
    e.withdraw(&lp, shares / 2).unwrap();
    e.check_invariants();
}
