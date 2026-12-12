"use client";

import { useMemo } from "react";
import type { CoverRow, PricePoint } from "@/lib/api";
import { USDC } from "@/lib/program";
import { px } from "@/lib/format";

type Candle = { t: number; o: number; h: number; l: number; c: number };

function toCandles(history: PricePoint[], bucket: number): Candle[] {
  const out: Candle[] = [];
  for (const p of history) {
    const v = p.price / USDC;
    const t = Math.floor(p.t / bucket) * bucket;
    const last = out[out.length - 1];
    if (last && last.t === t) {
      last.h = Math.max(last.h, v);
      last.l = Math.min(last.l, v);
      last.c = v;
    } else {
      out.push({ t, o: last ? last.c : v, h: v, l: v, c: v });
    }
  }
  return out;
}

const hhmm = (t: number) => new Date(t * 1000).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" });

export function PriceChart({ history, bucket, spot, covers, liq, liqLabel, coverLabel, waiting }: {
  history: PricePoint[];
  bucket: number;
  spot: number;
  covers: CoverRow[];
  liq: number;
  liqLabel: string;
  coverLabel: string;
  waiting: string;
}) {
  const W = 960, H = 420, PR = 72, PB = 26, PT = 12;
  const candles = useMemo(() => toCandles(history, bucket), [history, bucket]);
  if (candles.length < 2) {
    return (
      <svg className="chart" viewBox={`0 0 ${W} ${H}`} role="img" aria-label={waiting}>
        <text x={(W - PR) / 2} y={H / 2} className="chart-empty" textAnchor="middle">{waiting}</text>
      </svg>
    );
  }

  const strikes = covers.map((c) => c.strike / USDC);
  const hiP = Math.max(...candles.map((c) => c.h)), loP = Math.min(...candles.map((c) => c.l));
  // Keep the liquidation line in view, but don't let a far strike flatten the candles.
  const range = Math.max(hiP - loP, spot * 0.004);
  const reach = (v: number) => v > loP - range * 3 && v < hiP + range * 3;
  const lines = [...strikes.filter(reach), ...(liq > 0 && reach(liq) ? [liq] : [])];
  let lo = Math.min(loP, ...lines), hi = Math.max(hiP, ...lines);
  const pad = (hi - lo) * 0.08 || 0.5;
  lo -= pad; hi += pad;

  const plotW = W - PR, plotH = H - PB - PT;
  const y = (v: number) => PT + plotH - ((v - lo) / (hi - lo)) * plotH;
  const slot = plotW / Math.max(candles.length, 30);
  const x = (i: number) => plotW - (candles.length - i - 0.5) * slot;
  const bw = Math.max(2, Math.min(10, slot * 0.6));
  const ticks = [0, 1, 2, 3, 4].map((k) => lo + ((hi - lo) * (k + 0.5)) / 5);
  const timeEvery = Math.max(1, Math.ceil(candles.length / 6));
  const last = candles[candles.length - 1].c;
  const liqVisible = liq > 0 && liq > lo && liq < hi;
  // Off-scale liquidation level: pin a strip to the edge it lies beyond.
  const liqPinned = liq > 0 && !liqVisible ? (liq < lo ? "bottom" : "top") : null;
  const pinY = liqPinned === "bottom" ? PT + plotH - 30 : PT;

  return (
    <svg className="chart" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="SOL/USD">
      {ticks.map((v, k) => (
        <g key={k}>
          <line x1="0" x2={plotW} y1={y(v)} y2={y(v)} className="grid" />
          <text x={W - 6} y={y(v) + 4} textAnchor="end" className="axis">{px(v)}</text>
        </g>
      ))}
      {candles.map((c, i) =>
        i % timeEvery === 0 && i > 0 ? (
          <text key={c.t} x={x(i)} y={H - 6} textAnchor="middle" className="axis">{hhmm(c.t)}</text>
        ) : null,
      )}

      {liqVisible && (
        <g>
          {liq < last
            ? <rect x="0" width={plotW} y={y(liq)} height={Math.max(0, PT + plotH - y(liq))} className="liq-band" />
            : <rect x="0" width={plotW} y={PT} height={Math.max(0, y(liq) - PT)} className="liq-band" />}
          <line x1="0" x2={plotW} y1={y(liq)} y2={y(liq)} className="liq-line" />
          <text x="10" y={liq < last ? y(liq) + 17 : y(liq) - 8} className="liq-text">{liqLabel.toUpperCase()} · {px(liq)}</text>
          <rect x={plotW + 4} y={y(liq) - 10} width={PR - 8} height="20" rx="3" className="tag-liq" />
          <text x={W - 6 - 4} y={y(liq) + 4} textAnchor="end" className="tag-liq-text">{px(liq)}</text>
        </g>
      )}
      {liqPinned && (
        <g>
          <rect x="0" width={plotW} y={pinY} height="30" className="liq-band strong" />
          <line x1="0" x2={plotW} y1={liqPinned === "bottom" ? pinY : pinY + 30} y2={liqPinned === "bottom" ? pinY : pinY + 30} className="liq-line" />
          <text x="10" y={pinY + 19} className="liq-text">{liqLabel.toUpperCase()} {liqPinned === "bottom" ? "↓" : "↑"}</text>
          <rect x={plotW + 4} y={pinY + 5} width={PR - 8} height="20" rx="3" className="tag-liq" />
          <text x={W - 6 - 4} y={pinY + 19} textAnchor="end" className="tag-liq-text">{px(liq)}</text>
        </g>
      )}
      {strikes.filter((s) => s > lo && s < hi).map((s, i) => (
        <g key={i}>
          <line x1="0" x2={plotW} y1={y(s)} y2={y(s)} className="cover-line" />
          <text x="10" y={y(s) - 6} className="cover-text">{coverLabel.toUpperCase()} · {px(s)}</text>
        </g>
      ))}

      {candles.map((c, i) => {
        const up = c.c >= c.o;
        const top = y(Math.max(c.o, c.c)), bot = y(Math.min(c.o, c.c));
        return (
          <g key={c.t} className={up ? "up" : "down"}>
            <line x1={x(i)} x2={x(i)} y1={y(c.h)} y2={y(c.l)} className="wick" />
            <rect x={x(i) - bw / 2} y={top} width={bw} height={Math.max(1, bot - top)} className="body" />
          </g>
        );
      })}

      <line x1="0" x2={plotW} y1={y(last)} y2={y(last)} className="last-line" />
      <rect x={plotW + 4} y={y(last) - 10} width={PR - 8} height="20" rx="3" className="tag-last" />
      <text x={W - 6 - 4} y={y(last) + 4} textAnchor="end" className="tag-last-text">{px(last)}</text>
    </svg>
  );
}
