<script setup lang="ts">
/** Price with real axes, candles or a line, volume under it, and a card that reads the bar under the pointer. */
import { computed, ref } from "vue";
import type { Analysis, BarPoint } from "../api";
import { clock, day, dayTime, money } from "../format";
import { LineChart } from "lucide-vue-next";
import AppEmpty from "./ui/AppEmpty.vue";

const props = withDefaults(
    defineProps<{
        analysis: Analysis;
        bars?: BarPoint[];
        empty?: string;
        compact?: boolean;
        mode?: "line" | "candles";
        resolution?: string;
    }>(),
    {
        compact: false,
        mode: "candles",
        resolution: "daily",
    },
);
const a = computed(() => props.analysis);
const series = computed(() => props.bars ?? a.value.bars);
const emptyText = computed(
    () =>
        props.empty ??
        "No price history stored yet — open this instrument once the next poll has run.",
);

const intraday = computed(() => props.resolution === "15m" || props.resolution === "60m");
const candleSeries = computed(
    () =>
        props.mode === "candles" &&
        series.value.length > 1 &&
        series.value.every(
            (b) =>
                typeof b.open === "number" &&
                typeof b.high === "number" &&
                typeof b.low === "number",
        ),
);
const stamp = (ts: string): string => (intraday.value ? dayTime(ts) : day(ts));
const axisLabel = (ts: string): string => (props.resolution === "15m" ? clock(ts) : day(ts));

const compactVolume = (n: number): string => {
    if (n >= 1e7) return `${(n / 1e7).toFixed(1)}Cr`;
    if (n >= 1e5) return `${(n / 1e5).toFixed(1)}L`;
    if (n >= 1000) return `${(n / 1000).toFixed(0)}k`;
    return String(n);
};

/** The phone's tape: the shape of the move, no axes, stretched to the card. */
const spark = computed(() => {
    const bars = series.value;
    if (bars.length < 2) return null;
    const closes = bars.map((b) => b.close);
    const lo = Math.min(...closes);
    const hi = Math.max(...closes);
    const pad = (hi - lo || lo * 0.02) * 0.08;
    const bottom = lo - pad;
    const span = hi + pad - bottom || 1;
    const W = 1000;
    const H = 240;
    const x = (i: number): number => (i * W) / (closes.length - 1);
    const y = (v: number): number => H - ((v - bottom) * H) / span;
    const line = closes.map((c, i) => `${x(i).toFixed(1)},${y(c).toFixed(1)}`).join(" ");
    return {
        area: `0,${H} ${line} ${W},${H}`,
        line,
        lastY: y(closes[closes.length - 1]),
        lastPct: (y(closes[closes.length - 1]) / H) * 100,
        first: bars[0].ts,
        last: bars[bars.length - 1].ts,
    };
});

const w = 900;
const h = 236;
const right = 18;
const top = 12;
const bottom = 26;
const volH = 34;
const volGap = 8;
const priceBottom = h - bottom - volH - volGap;
const volTop = priceBottom + volGap;
const volBottom = h - bottom;

const geo = computed(() => {
    const closes = series.value.map((b) => b.close);
    if (closes.length < 2) return null;
    const fund = a.value.instrument.class === "mutual_fund";
    // A fund's exit is a NAV: the return the owner asked for, on what they paid.
    const priced =
        a.value.position && a.value.instrument.target_profit_pct !== null
            ? a.value.position.avg_cost * (1 + a.value.instrument.target_profit_pct / 100)
            : null;
    const target = fund ? priced : null;
    const low = Math.min(...closes);
    const high = Math.max(...closes);
    // A reference far outside the price series is a bad number, not a line worth drawing: it
    // would flatten the chart for stocks (which carry SMAs) while a fund, with none, looked fine.
    const usable = (v: number | null | undefined): v is number =>
        typeof v === "number" && Number.isFinite(v) && v > low * 0.5 && v < high * 1.5;
    const rawRefs = fund
        ? target === null
            ? []
            : [target]
        : a.value.indicators
          ? [a.value.indicators.sma50, a.value.indicators.sma200]
          : [];
    const refs = rawRefs.filter(usable);
    const rawLo = Math.min(...closes, ...refs);
    const rawHi = Math.max(...closes, ...refs);
    const air = (rawHi - rawLo || rawLo * 0.02) * 0.08;
    const lo = rawLo - air;
    const hi = rawHi + air;
    const span = hi - lo || 1;
    const ticks = [0, 1, 2, 3].map((n) => lo + ((hi - lo) * n) / 3);
    // The gutter is the widest tick, not a fixed 68 units the stretched card turns into ~88px.
    const widest = Math.max(...ticks.map((v) => money(v, 0).length));
    const padLeft = widest * 6 + 14;
    const x = (i: number): number => padLeft + (i * (w - padLeft - right)) / (closes.length - 1);
    const y = (v: number): number => top + ((hi - v) * (priceBottom - top)) / span;
    const path = closes
        .map((c, i) => `${i === 0 ? "M" : "L"}${x(i).toFixed(1)},${y(c).toFixed(1)}`)
        .join(" ");
    const marks = [0, 0.25, 0.5, 0.75, 1].map((f) => Math.round(f * (closes.length - 1)));
    const bodyW = Math.max(1, ((w - padLeft - right) / Math.max(1, closes.length - 1)) * 0.496);
    const volumes = series.value.map((b) => b.volume ?? 0);
    const volMax = Math.max(...volumes, 0);
    const volY = (v: number): number => (volMax > 0 ? volBottom - (v / volMax) * volH : volBottom);
    return {
        closes,
        fund,
        target,
        x,
        y,
        path,
        ticks,
        marks,
        padLeft,
        bodyW,
        volumes,
        volMax,
        volY,
        lo,
        hi,
    };
});

const avgCost = computed(() => {
    const cost = a.value.position?.avg_cost ?? null;
    const g = geo.value;
    if (cost === null || !g) return null;
    // An average from months ago is not a line on a one-day chart: it would sit off-canvas and
    // flatten the candles if it stretched the scale. Draw it only when it is in the view.
    return cost >= g.lo && cost <= g.hi ? cost : null;
});

const hoverIndex = ref<number | null>(null);

/** One bar, in the shape every readout needs. */
function reading(i: number) {
    const g = geo.value;
    const bars = series.value;
    const bar = bars[i];
    if (!g || !bar) return null;
    const prev = i > 0 ? bars[i - 1].close : null;
    return {
        x: g.x(i),
        y: g.y(bar.close),
        left: g.x(i) < w / 2,
        time: stamp(bar.ts),
        open: bar.open ?? bar.close,
        high: bar.high ?? bar.close,
        low: bar.low ?? bar.close,
        close: bar.close,
        change: prev === null || prev === 0 ? null : ((bar.close - prev) / prev) * 100,
        volume: bar.volume ?? 0,
        hasVolume: typeof bar.volume === "number",
    };
}

function onMove(e: PointerEvent): void {
    const g = geo.value;
    if (!g) return;
    const box = (e.currentTarget as SVGSVGElement).getBoundingClientRect();
    if (box.width === 0) return;
    const x = ((e.clientX - box.left) / box.width) * w;
    const left = g.padLeft;
    const edge = w - right;
    if (x < left || x > edge) {
        hoverIndex.value = null;
        return;
    }
    const n = g.closes.length;
    const idx = Math.round(((x - left) / (edge - left)) * (n - 1));
    hoverIndex.value = Math.min(n - 1, Math.max(0, idx));
}

const hover = computed(() => {
    const i = hoverIndex.value;
    return i === null ? null : reading(i);
});

const signedPct = (v: number | null): string =>
    v === null ? "—" : `${v < 0 ? "−" : "+"}${Math.abs(v).toFixed(2)}%`;
const moveTone = (v: number | null): string => (v === null || v === 0 ? "" : v > 0 ? "up" : "down");

const tipStyle = computed(() => {
    const hv = hover.value;
    if (!hv) return {};
    const at = Math.min(78, Math.max(22, (hv.y / h) * 100));
    return {
        left: `${(hv.x / w) * 100}%`,
        top: `${at}%`,
        transform: hv.left ? "translate(16px, -50%)" : "translate(calc(-100% - 16px), -50%)",
    };
});

const refs = computed(() => {
    const g = geo.value;
    if (!g) return [];
    const at = (v: number, label: string, tone: string, dash: string) => ({
        v,
        label,
        tone,
        dash,
        y: g.y(v).toFixed(1),
    });
    if (g.fund)
        return g.target === null ? [] : [at(g.target, "TARGET", "var(--stamp-oxide)", "4 4")];
    const out = [];
    if (avgCost.value !== null) out.push(at(avgCost.value, "AVG", "var(--ink-secondary)", "4 4"));
    const ind = a.value.indicators;
    if (ind) {
        out.push(at(ind.sma50, "SMA50", "var(--ink-tertiary)", "1 4"));
        out.push(at(ind.sma200, "SMA200", "var(--stamp-oxide)", "1 4"));
    }
    // A stock with no position and no indicators has no reference lines; an empty list must not
    // reach the label-spreading below, which reads the last element.
    if (out.length === 0) return out;
    // Two refs a few rupees apart land on one line; spread the labels, not the values.
    const gap = 11;
    const sorted = [...out].sort((p, q) => Number(p.y) - Number(q.y));
    for (let i = 1; i < sorted.length; i++) {
        const prev = Number(sorted[i - 1].y);
        if (Number(sorted[i].y) - prev < gap) sorted[i].y = (prev + gap).toFixed(1);
    }
    const over = Number(sorted[sorted.length - 1].y) - (priceBottom - 4);
    if (over > 0) for (const r of sorted) r.y = (Number(r.y) - over).toFixed(1);
    return out;
});
</script>

<template>
    <AppEmpty v-if="!geo" compact :icon="LineChart" :text="emptyText" />
    <figure v-else-if="compact && spark" class="spark">
        <svg viewBox="0 0 1000 240" preserveAspectRatio="none" aria-hidden="true">
            <defs>
                <linearGradient id="spark-fill" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0" stop-color="var(--brand)" stop-opacity=".22" />
                    <stop offset="1" stop-color="var(--brand)" stop-opacity="0" />
                </linearGradient>
            </defs>
            <polygon :points="spark.area" fill="url(#spark-fill)" />
            <polyline
                :points="spark.line"
                fill="none"
                stroke="var(--ink)"
                stroke-width="2"
                stroke-linejoin="round"
                vector-effect="non-scaling-stroke"
            />
            <circle
                cx="996"
                :cy="spark.lastY"
                r="4"
                fill="var(--brand)"
                stroke="var(--paper-raised)"
                stroke-width="2"
                vector-effect="non-scaling-stroke"
            />
        </svg>
        <span class="spark-dot" :style="{ top: `${spark.lastPct}%` }"></span>
        <figcaption class="spark-cap">
            <span>{{ day(spark.first) }}</span>
            <span v-if="avgCost !== null">avg cost {{ money(avgCost) }}</span>
            <span>{{ day(spark.last) }}</span>
        </figcaption>
    </figure>
    <figure v-else class="chart">
        <div class="plot">
            <svg
                :viewBox="`0 0 ${w} ${h}`"
                role="img"
                :aria-label="`${a.instrument.name}, ${candleSeries ? 'candlestick' : 'close'} chart, last ${geo.closes.length} sessions`"
                @pointermove="onMove"
                @pointerdown="onMove"
                @pointerleave="hoverIndex = null"
            >
                <defs>
                    <linearGradient id="chart-fill" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="0" stop-color="var(--brand)" stop-opacity=".22" />
                        <stop offset="1" stop-color="var(--brand)" stop-opacity="0" />
                    </linearGradient>
                </defs>
                <template v-for="(v, n) in geo.ticks" :key="`g${n}`">
                    <line
                        :x1="geo.padLeft"
                        :x2="w - right"
                        :y1="geo.y(v).toFixed(1)"
                        :y2="geo.y(v).toFixed(1)"
                        stroke="var(--rule-subtle)"
                        stroke-dasharray="2 4"
                    />
                    <text
                        :x="geo.padLeft - 8"
                        :y="(geo.y(v) + 3.5).toFixed(1)"
                        text-anchor="end"
                        font-size="10"
                        font-family="var(--font-ledger)"
                        fill="var(--ink-tertiary)"
                    >
                        {{ money(v, 0) }}
                    </text>
                </template>
                <line
                    :x1="geo.padLeft"
                    :x2="w - right"
                    :y1="priceBottom"
                    :y2="priceBottom"
                    stroke="var(--rule)"
                />
                <line
                    :x1="geo.padLeft"
                    :x2="geo.padLeft"
                    :y1="top"
                    :y2="priceBottom"
                    stroke="var(--rule)"
                />
                <template v-if="candleSeries">
                    <template v-for="(bar, i) in series" :key="`c${i}`">
                        <line
                            :x1="geo.x(i).toFixed(1)"
                            :x2="geo.x(i).toFixed(1)"
                            :y1="geo.y(bar.high ?? bar.close).toFixed(1)"
                            :y2="geo.y(bar.low ?? bar.close).toFixed(1)"
                            stroke-width="1"
                            :stroke="
                                bar.close >= (bar.open ?? bar.close)
                                    ? 'var(--green)'
                                    : 'var(--stamp-oxide)'
                            "
                        />
                        <rect
                            :x="(geo.x(i) - geo.bodyW / 2).toFixed(1)"
                            :y="geo.y(Math.max(bar.open ?? bar.close, bar.close)).toFixed(1)"
                            :width="geo.bodyW.toFixed(1)"
                            :height="
                                Math.max(
                                    1,
                                    Math.abs(geo.y(bar.open ?? bar.close) - geo.y(bar.close)),
                                ).toFixed(1)
                            "
                            :fill="
                                bar.close >= (bar.open ?? bar.close)
                                    ? 'var(--green)'
                                    : 'var(--stamp-oxide)'
                            "
                        />
                    </template>
                </template>
                <template v-else>
                    <path
                        :d="`${geo.path} L${geo.x(geo.closes.length - 1).toFixed(1)},${priceBottom} L${geo.padLeft},${priceBottom} Z`"
                        fill="url(#chart-fill)"
                    />
                    <path
                        :d="geo.path"
                        fill="none"
                        stroke="var(--ink)"
                        stroke-width="2"
                        stroke-linejoin="round"
                    />
                </template>
                <circle
                    v-if="!candleSeries"
                    :cx="geo.x(geo.closes.length - 1).toFixed(1)"
                    :cy="geo.y(geo.closes[geo.closes.length - 1]).toFixed(1)"
                    r="4"
                    fill="var(--brand)"
                    stroke="var(--paper-raised)"
                    stroke-width="2"
                />
                <template v-if="geo.volMax > 0">
                    <line
                        :x1="geo.padLeft"
                        :x2="w - right"
                        :y1="volBottom"
                        :y2="volBottom"
                        stroke="var(--rule)"
                    />
                    <text
                        :x="geo.padLeft - 8"
                        :y="volTop + 8"
                        text-anchor="end"
                        font-size="9"
                        font-family="var(--font-ledger)"
                        fill="var(--ink-tertiary)"
                    >
                        {{ compactVolume(geo.volMax) }}
                    </text>
                    <template v-for="(bar, i) in series" :key="`v${i}`">
                        <rect
                            :x="(geo.x(i) - geo.bodyW / 2).toFixed(1)"
                            :y="geo.volY(bar.volume ?? 0).toFixed(1)"
                            :width="geo.bodyW.toFixed(1)"
                            :height="Math.max(0, volBottom - geo.volY(bar.volume ?? 0)).toFixed(1)"
                            :fill="
                                bar.close >= (bar.open ?? bar.close)
                                    ? 'var(--green)'
                                    : 'var(--stamp-oxide)'
                            "
                            opacity="0.45"
                        />
                    </template>
                </template>
                <template v-for="(r, n) in refs" :key="`r${n}`">
                    <line
                        :x1="geo.padLeft"
                        :x2="w - right"
                        :y1="r.y"
                        :y2="r.y"
                        :stroke="r.tone"
                        :stroke-dasharray="r.dash"
                    />
                    <text
                        :x="w - right - 8"
                        stroke="var(--paper-raised)"
                        stroke-width="3"
                        paint-order="stroke"
                        :y="(Number(r.y) - 5).toFixed(1)"
                        text-anchor="end"
                        font-size="10"
                        font-family="var(--font-ledger)"
                        :fill="r.tone"
                    >
                        {{ r.label }} {{ money(r.v, 0) }}
                    </text>
                </template>
                <template v-for="(i, n) in geo.marks" :key="`d${n}`">
                    <text
                        :x="geo.x(i).toFixed(1)"
                        :y="h - 10"
                        :text-anchor="
                            n === 0 ? 'start' : n === geo.marks.length - 1 ? 'end' : 'middle'
                        "
                        font-size="10"
                        font-family="var(--font-ledger)"
                        fill="var(--ink-tertiary)"
                    >
                        {{ axisLabel(series[i].ts) }}
                    </text>
                </template>
                <g v-if="hover" pointer-events="none">
                    <line
                        :x1="hover.x.toFixed(1)"
                        :x2="hover.x.toFixed(1)"
                        :y1="top"
                        :y2="volBottom"
                        stroke="var(--rule-strong)"
                        stroke-dasharray="3 3"
                    />
                    <circle
                        v-if="!candleSeries"
                        :cx="hover.x.toFixed(1)"
                        :cy="hover.y.toFixed(1)"
                        r="4"
                        fill="var(--brand)"
                        stroke="var(--paper-raised)"
                        stroke-width="2"
                    />
                </g>
            </svg>
            <div v-if="hover" class="tip" :style="tipStyle" aria-hidden="true">
                <div class="tip-head">
                    <span class="num">{{ hover.time }}</span>
                    <b class="num" :class="moveTone(hover.change)">{{ signedPct(hover.change) }}</b>
                </div>
                <div class="tip-grid">
                    <div>
                        <span>Open</span><b class="num">{{ money(hover.open) }}</b>
                    </div>
                    <div>
                        <span>High</span><b class="num">{{ money(hover.high) }}</b>
                    </div>
                    <div>
                        <span>Low</span><b class="num">{{ money(hover.low) }}</b>
                    </div>
                    <div>
                        <span>Close</span><b class="num">{{ money(hover.close) }}</b>
                    </div>
                </div>
                <div class="tip-foot">
                    <span>Volume</span>
                    <b class="num">{{ hover.hasVolume ? compactVolume(hover.volume) : "—" }}</b>
                </div>
            </div>
        </div>
    </figure>
</template>

<style scoped>
.spark {
    margin: 0;
    padding: 4px 16px 0;
    position: relative;
}
.spark svg {
    width: 100%;
    height: 110px;
    display: block;
}
.spark-dot {
    position: absolute;
    right: 14px;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--brand);
    box-shadow: 0 0 0 2px var(--paper-raised);
    transform: translateY(-50%);
}
.spark-cap {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-family: var(--font-ledger);
    font-size: 9px;
    color: var(--ink-tertiary);
    margin-top: 4px;
}
.plot {
    position: relative;
}
.chart svg {
    display: block;
    width: 100%;
    height: auto;
    aspect-ratio: 900 / 236;
    touch-action: pan-y;
}
.tip {
    position: absolute;
    z-index: 2;
    min-width: 218px;
    padding: 8px 10px 7px;
    background: var(--paper-raised);
    border: 1px solid var(--rule-strong);
    border-radius: var(--radius-sm);
    box-shadow: 0 8px 20px color-mix(in srgb, var(--ink) 16%, transparent);
    pointer-events: none;
}
.tip-head {
    display: flex;
    justify-content: space-between;
    gap: 12px;
    padding-bottom: 6px;
    border-bottom: 1px solid var(--rule-subtle);
    font-size: 11px;
    color: var(--ink);
}
.tip-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 6px 18px;
    margin: 8px 0 0;
}
.tip-grid div {
    display: flex;
    flex-direction: column;
    gap: 1px;
}
.tip-grid span {
    font-size: 9px;
    font-weight: 650;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
}
.tip-grid b {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink);
}
.tip-foot {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    margin-top: 7px;
    padding-top: 6px;
    border-top: 1px solid var(--rule-subtle);
}
.tip-foot span {
    font-size: 9px;
    font-weight: 650;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
}
.tip-foot b {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink);
}
.up {
    color: var(--green);
}
.down {
    color: var(--stamp-oxide);
}
</style>
