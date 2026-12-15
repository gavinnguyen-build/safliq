# Validated Cover v2 inputs (SPEC 6.8)

The API needs the first two files in `backend/data/` to start (it fits the cover model from the sample
and reads the per-tier decisions from the calibration). They are the one-shot validation outputs
from Dec 13, copied here unchanged so a fresh clone can run:

```bash
cd backend && mkdir -p data
cp validated/calibration_v3.json data/
gunzip -c validated/sample_v3.json.gz > data/sample_v3.json
gunzip -c validated/sample_onchain_24h.json.gz > data/sample_onchain_24h.json   # Explore scoring sample; rebuilt from scratch if missing (slow)
(cd data && shasum -a 256 -c ../validated/SHA256SUMS)   # optional: same bytes as the validation run
```

Every number in them comes from mainnet pools via the CoinGecko API (`cmd/validate`).
