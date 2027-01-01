<script setup lang="ts">
/**
 * The book as a statement: what it is worth, what moved last, and what is held. Everything on the
 * page comes from the one dashboard call, which already answers 304 when nothing changed. The
 * review queue is not here — a pending decision leads to its own page.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { ChevronRight, RefreshCw, Trash2, Wallet } from "lucide-vue-next";
import {
    api,
    dashboardCached,
    type Dashboard,
    type FreshListing,
    type Mode,
    type PositionRow,
    type Trade,
    type WatchRow,
} from "../api";
import { clock, histDate, money, prettyName, units } from "../format";
import AppEmpty from "../components/ui/AppEmpty.vue";
import AppPager from "../components/ui/AppPager.vue";
import IpoPanel from "../components/IpoPanel.vue";

const route = useRoute();
const router = useRouter();
const data = ref<Dashboard | null>(null);
const error = ref("");
const busy = ref(false);
const ipoPanel = ref<{ sync: () => Promise<void> } | null>(null);
const filter = ref<"all" | "stock" | "fund">("all");

type BookMode = "long" | "trade" | "watching" | "ipo";
const mode = computed<BookMode>(() => {
    const m = route.query.mode;
    if (m === "trade" || m === "watching" || m === "ipo") return m;
    return "long";
});
const isTrade = computed(() => mode.value === "trade");
const isWatching = computed(() => mode.value === "watching");
const isIpo = computed(() => mode.value === "ipo");
/** The issue the search chose, which opens the form on arrival. */
const addSymbol = computed(() => {
    const raw = route.query.add;
    return typeof raw === "string" && raw.trim() ? raw.trim() : null;
});
/** A name typed into the search that is not in NSE's list — a closed issue, added by hand. */
const addName = computed(() => {
    const raw = route.query.name;
    return typeof raw === "string" && raw.trim() ? raw.trim() : null;
});
const dashMode = computed<Mode>(() => (mode.value === "trade" ? "trade" : "long"));

const positions = computed(() => data.value?.positions ?? []);
const stocks = computed(() => positions.value.filter((p) => p.class === "stock"));
const funds = computed(() => positions.value.filter((p) => p.class !== "stock"));

const holdingPnl = (p: PositionRow): number => (p.value ?? p.qty * p.avg_cost) - p.qty * p.avg_cost;
const holdingPct = (p: PositionRow): number =>
    p.qty * p.avg_cost > 0 ? (holdingPnl(p) / (p.qty * p.avg_cost)) * 100 : 0;

/** Most profit first, the deepest loss last; a row with no live price has nothing to rank. */
const shown = computed(() => {
    const rows =
        filter.value === "all"
            ? positions.value
            : filter.value === "stock"
              ? stocks.value
              : funds.value;
    return [...rows].sort((a, b) => {
        const av = a.value === null ? Number.NEGATIVE_INFINITY : holdingPnl(a);
        const bv = b.value === null ? Number.NEGATIVE_INFINITY : holdingPnl(b);
        return bv - av;
    });
});

const worth = (rows: PositionRow[]): number =>
    rows.reduce((n, p) => n + (p.value ?? p.qty * p.avg_cost), 0);
const cost = (rows: PositionRow[]): number => rows.reduce((n, p) => n + p.qty * p.avg_cost, 0);

const invested = computed(() => cost(positions.value));
const value = computed(() => worth(positions.value));
const whole = computed(() => money(Math.trunc(value.value), 0));
const cents = computed(() => {
    const part = Math.round(Math.abs(value.value - Math.trunc(value.value)) * 100);
    return String(part).padStart(2, "0");
});
const pnl = computed(() => value.value - invested.value);
const pnlPct = computed(() => (invested.value > 0 ? (pnl.value / invested.value) * 100 : 0));
const stockPct = computed(() => (value.value > 0 ? (worth(stocks.value) / value.value) * 100 : 0));

const signed = (n: number, decimals = 2): string =>
    `${n > 0 ? "+" : n < 0 ? "−" : ""}${money(Math.abs(n), decimals)}`;
const pnlTone = computed(() => (pnl.value > 0 ? "up" : pnl.value < 0 ? "down" : ""));

/** The queue's own endpoint carries the count and the money; the page reads it beside the book. */
const pending = ref<{ count: number; needed: number }>({ count: 0, needed: 0 });

async function loadPending(mode: Mode): Promise<void> {
    try {
        const res = await api.decisions({ status: "pending", mode, limit: 1 });
        const data = res.data!;
        pending.value = { count: data.counts.pending, needed: data.needed };
    } catch {
        /* the strip is a hint; a failed read leaves the last numbers */
    }
}

const fills = computed(() => (data.value?.recent_trades ?? []).slice(0, 5));
const net = computed(() =>
    fills.value.reduce((n, t) => n + (t.side === "sell" ? 1 : -1) * t.qty * t.price, 0),
);

function isToday(iso: string): boolean {
    const at = new Date(iso);
    const now = new Date();
    return (
        at.getFullYear() === now.getFullYear() &&
        at.getMonth() === now.getMonth() &&
        at.getDate() === now.getDate()
    );
}

const fillDay = (t: Trade): string => (isToday(t.traded_at) ? "Today" : histDate(t.traded_at));

const fillGroups = computed(() => {
    const groups: { day: string; rows: Trade[] }[] = [];
    for (const t of fills.value) {
        const day = fillDay(t);
        const last = groups[groups.length - 1];
        if (last && last.day === day) last.rows.push(t);
        else groups.push({ day, rows: [t] });
    }
    return groups;
});

const holdingMeta = (p: PositionRow): string => {
    const named = p.name && p.name !== p.symbol;
    return p.class === "stock"
        ? `${named ? `${p.symbol} · ` : ""}${units(p.qty)} shares @ ${money(p.avg_cost)}`
        : `${units(p.qty)} units · NAV ${money(p.avg_cost)}`;
};

/* The dashboard carries no price history, so each row's tape is one analysis read, cached for
   five minutes and capped at eight rows. */
const sparks = ref<Record<string, number[]>>({});
const sparkCache = new Map<string, { at: number; points: number[] }>();

function tapePoints(points: number[] | undefined): string {
    if (!points || points.length < 2) return "";
    const lo = Math.min(...points);
    const hi = Math.max(...points);
    const span = hi - lo || lo * 0.02 || 1;
    return points
        .map((v, i) => {
            const x = (i * 110) / (points.length - 1);
            const y = 28 - ((v - lo) / span) * 26;
            return `${x.toFixed(1)},${y.toFixed(1)}`;
        })
        .join(" ");
}

const pointsOf = (p: PositionRow): number[] | undefined => sparks.value[p.symbol];

function dirOf(p: PositionRow): "up" | "down" | "flat" {
    const pts = pointsOf(p);
    if (!pts || pts.length < 2) return "flat";
    const last = pts[pts.length - 1];
    if (last > pts[0]) return "up";
    if (last < pts[0]) return "down";
    return "flat";
}

async function loadSparks(rows: PositionRow[]): Promise<void> {
    const now = Date.now();
    await Promise.all(
        rows.slice(0, 8).map(async (p) => {
            const hit = sparkCache.get(p.symbol);
            if (hit && now - hit.at < 5 * 60_000) {
                sparks.value = { ...sparks.value, [p.symbol]: hit.points };
                return;
            }
            try {
                const a = await api.analysis(p.symbol);
                const points = a.bars.slice(-60).map((b) => b.close);
                if (points.length < 2) return;
                sparkCache.set(p.symbol, { at: now, points });
                sparks.value = { ...sparks.value, [p.symbol]: points };
            } catch {
                /* a row without a tape is still a usable row */
            }
        }),
    );
}

/* Watching: the names that ran and fell, kept until they turn or their lease ends. */
const watchRows = ref<WatchRow[]>([]);
const watchTotal = ref(0);
const freshRows = ref<FreshListing[]>([]);
const watchBy = computed(() => {
    const raw = route.query.by;
    return raw === "model" || raw === "user" ? raw : "";
});
const watchLimit = computed(() => {
    const n = Number(route.query.limit);
    return [25, 50, 100].includes(n) ? n : 25;
});
const watchOffset = computed(() => Math.max(0, Number(route.query.offset ?? 0) || 0));
const WATCH_FILTERS = [
    { id: "", label: "All" },
    { id: "model", label: "Model" },
    { id: "user", label: "You" },
] as const;

async function loadWatch(): Promise<void> {
    const [page, fresh] = await Promise.all([
        api.watchlist(watchOffset.value, watchLimit.value, watchBy.value),
        api.freshListings().catch(() => freshRows.value),
    ]);
    watchRows.value = page.rows;
    watchTotal.value = page.total;
    freshRows.value = fresh;
}

function watchPage(next: number): void {
    void router.push({ path: "/", query: { ...route.query, offset: String(next) } });
}

function watchSize(size: number): void {
    void router.push({ path: "/", query: { ...route.query, offset: "0", limit: String(size) } });
}

function pickWatchBy(next: string): void {
    const q = { ...route.query, offset: undefined } as Record<string, string | undefined>;
    if (next) q.by = next;
    else delete q.by;
    void router.push({ path: "/", query: q });
}

async function removeWatch(row: WatchRow): Promise<void> {
    if (busy.value) return;
    busy.value = true;
    try {
        await api.removeWatch(row.symbol);
        const left = Math.max(0, watchTotal.value - 1);
        if (left > 0 && watchOffset.value >= left) {
            watchPage(Math.floor((left - 1) / watchLimit.value) * watchLimit.value);
            return;
        }
        await loadWatch();
    } catch (e) {
        error.value = String(e);
    } finally {
        busy.value = false;
    }
}

const shortSymbol = (symbol: string): string => symbol.replace(/\.(NS|BO)$/, "");
const fellText = (r: WatchRow): string =>
    r.fell_pct === null ? "—" : `${r.fell_pct < 0 ? "−" : ""}${Math.abs(r.fell_pct).toFixed(1)}%`;
const stateLabel = (s: string): string => s.charAt(0).toUpperCase() + s.slice(1);
const stateClass = (s: string): string => (s === "turning" ? "ok" : s === "falling" ? "todo" : "");

function dirOfTape(points: number[] | undefined): "up" | "down" | "flat" {
    if (!points || points.length < 2) return "flat";
    const last = points[points.length - 1];
    if (last > points[0]) return "up";
    if (last < points[0]) return "down";
    return "flat";
}

function openWatch(row: WatchRow): void {
    void router.push(`/i/${encodeURIComponent(row.symbol)}`);
}

function openFresh(row: FreshListing): void {
    void router.push(`/i/${encodeURIComponent(row.symbol)}`);
}

const listedLabel = (days: number): string => (days <= 0 ? "today" : `${days}d ago`);
const pctText = (n: number): string =>
    `${n > 0 ? "+" : n < 0 ? "−" : ""}${Math.abs(n).toFixed(1)}%`;
const bandText = (r: FreshListing): string =>
    r.band_low !== null && r.band_high !== null
        ? `${money(r.band_low, 0)}–${money(r.band_high, 0)}`
        : "—";

const dashEtags: Partial<Record<Mode, string>> = {};
let loadSeq = 0;

async function load(): Promise<void> {
    const seq = ++loadSeq;
    busy.value = true;
    try {
        if (!isIpo.value && !isWatching.value) {
            const mode = dashMode.value;
            const res = await dashboardCached(mode, dashEtags[mode] ?? null);
            if (seq !== loadSeq) return;
            if (!res.notModified && res.data) data.value = res.data;
            if (res.etag) dashEtags[mode] = res.etag;
        }
        error.value = "";
        if (isWatching.value) {
            await loadWatch();
            if (seq !== loadSeq) return;
        } else if (!isIpo.value) {
            void loadSparks(data.value!.positions);
            void loadPending(dashMode.value);
        }
    } catch (e) {
        if (seq === loadSeq) error.value = String(e);
    } finally {
        if (seq === loadSeq) busy.value = false;
    }
}

async function refreshCurrent(): Promise<void> {
    if (isIpo.value) {
        busy.value = true;
        try {
            await ipoPanel.value?.sync();
        } finally {
            busy.value = false;
        }
        return;
    }
    await load();
}

function setMode(next: BookMode): void {
    void router.push({ path: "/", query: next === "long" ? {} : { mode: next } });
}

let timer: number | undefined;
onMounted(async () => {
    await load();
    timer = window.setInterval(() => void load(), 60_000);
});
onBeforeUnmount(() => window.clearInterval(timer));
watch([mode, watchOffset, watchLimit, watchBy], load);
</script>

<template>
    <div class="pg" :class="{ watching: isWatching }">
        <div v-if="error" class="error-band">
            Something failed: {{ error }}
            <button class="d-btn d-btn-xs" type="button" @click="load()">Retry</button>
        </div>

        <template v-else-if="data || isIpo || isWatching">
            <header class="pg-top">
                <div class="pg-main">
                    <div class="pg-eyebrow">
                        {{
                            isWatching
                                ? "Watchlist · waiting for the turn"
                                : isIpo
                                  ? "Book · issues"
                                  : isTrade
                                    ? "Short-term book · separate purse"
                                    : "Personal book · NSE"
                        }}
                    </div>
                    <h1 class="pg-title">Book</h1>
                    <div class="pg-sub">
                        {{
                            isWatching
                                ? `${watchTotal} ${watchTotal === 1 ? "stock" : "stocks"} watched`
                                : isIpo
                                  ? "Applications in flight, newest listing first"
                                  : isTrade
                                    ? `${positions.length} ${positions.length === 1 ? "position" : "positions"} · as of the last poll`
                                    : `${stocks.length} ${stocks.length === 1 ? "stock" : "stocks"} and ${funds.length} ${funds.length === 1 ? "fund" : "funds"} · as of the last poll`
                        }}
                    </div>
                    <div class="bk-seg">
                        <div class="dseg" role="group" aria-label="Which book">
                            <button
                                type="button"
                                :class="{ on: !isTrade && !isWatching && !isIpo }"
                                :aria-pressed="!isTrade && !isWatching && !isIpo"
                                @click="setMode('long')"
                            >
                                Long-term
                            </button>
                            <button
                                type="button"
                                :class="{ on: isTrade }"
                                :aria-pressed="isTrade"
                                @click="setMode('trade')"
                            >
                                Short-term
                            </button>
                            <button
                                type="button"
                                :class="{ on: isIpo }"
                                :aria-pressed="isIpo"
                                @click="setMode('ipo')"
                            >
                                IPO
                            </button>
                            <button
                                type="button"
                                :class="{ on: isWatching }"
                                :aria-pressed="isWatching"
                                @click="setMode('watching')"
                            >
                                Watching
                            </button>
                        </div>
                        <button
                            v-if="isWatching"
                            class="d-btn d-btn-xs bk-refresh"
                            type="button"
                            :disabled="busy"
                            aria-label="Refresh"
                            title="Refresh"
                            @click="load()"
                        >
                            <RefreshCw
                                :size="14"
                                :stroke-width="1.75"
                                :class="{ spin: busy }"
                                aria-hidden="true"
                            />
                        </button>
                    </div>
                </div>
                <div class="pg-side">
                    <div v-if="isWatching" class="dseg" role="group" aria-label="Who added it">
                        <button
                            v-for="f in WATCH_FILTERS"
                            :key="f.id"
                            type="button"
                            :class="{ on: watchBy === f.id }"
                            :aria-pressed="watchBy === f.id"
                            @click="pickWatchBy(f.id)"
                        >
                            {{ f.label }}
                        </button>
                    </div>
                    <div v-if="!isWatching" class="pg-acts">
                        <button
                            class="d-btn d-btn-xs"
                            type="button"
                            :disabled="busy"
                            aria-label="Refresh"
                            title="Refresh"
                            @click="refreshCurrent()"
                        >
                            <RefreshCw
                                :size="14"
                                :stroke-width="1.75"
                                :class="{ spin: busy }"
                                aria-hidden="true"
                            />
                        </button>
                    </div>
                </div>
            </header>

            <template v-if="!isWatching && !isIpo">
                <section class="statement">
                    <div class="slead">
                        <div class="pg-eyebrow">Portfolio value</div>
                        <div class="giant num">
                            {{ whole }}<small>.{{ cents }}</small>
                        </div>
                        <div class="delta" :class="pnlTone">
                            {{ signed(pnl) }}
                            <span class="hint"
                                >{{ signed(pnlPct, 1) }}% on {{ money(invested) }} invested</span
                            >
                        </div>
                        <div
                            class="alloc"
                            role="img"
                            :aria-label="`${stockPct.toFixed(0)}% stocks, ${(100 - stockPct).toFixed(0)}% funds`"
                        >
                            <i class="stocks" :style="{ width: `${stockPct}%` }"></i>
                            <i class="funds" :style="{ width: `${100 - stockPct}%` }"></i>
                        </div>
                        <div class="legend">
                            <span
                                ><i class="sw stocks"></i>Stocks
                                <b class="num">{{ money(worth(stocks)) }}</b></span
                            >
                            <span
                                ><i class="sw funds"></i>Funds
                                <b class="num">{{ money(worth(funds)) }}</b></span
                            >
                            <span class="free-mobile"
                                >Free <b class="num">{{ money(data?.available ?? 0) }}</b></span
                            >
                        </div>
                    </div>
                    <div class="smeta">
                        <div>
                            <span>Cost basis</span><b class="num">{{ money(invested) }}</b>
                        </div>
                        <div>
                            <span>Free to deploy</span
                            ><b class="num">{{ money(data?.available ?? 0) }}</b>
                        </div>
                        <div>
                            <span>Positions</span><b class="num">{{ positions.length }}</b>
                        </div>
                        <div>
                            <span>Book P&amp;L</span
                            ><b class="num" :class="pnlTone">{{ signed(pnl) }}</b>
                        </div>
                    </div>
                </section>

                <RouterLink to="/decisions" class="pending-strip">
                    <span class="pill p-a">PENDING</span>
                    <b
                        >{{ pending.count }}
                        {{ pending.count === 1 ? "suggestion" : "suggestions" }}
                        waiting</b
                    >
                    <span class="num hint">{{ money(pending.needed) }}</span>
                    <ChevronRight :size="14" :stroke-width="1.75" aria-hidden="true" />
                </RouterLink>

                <section v-if="fills.length" class="panel">
                    <div class="panel-head">
                        <h2>Recent<span class="desk-only"> fills</span></h2>
                        <span class="r"
                            >{{ fills.length }} {{ fills.length === 1 ? "fill" : "fills"
                            }}<span class="desk-only">
                                · net
                                <span class="num">{{ signed(net) }}</span></span
                            ></span
                        >
                    </div>
                    <div class="fill-list">
                        <template v-for="g in fillGroups" :key="g.day">
                            <div class="fill-day">
                                <b>{{ g.day }}</b><i></i>
                            </div>
                            <div v-for="t in g.rows" :key="t.id" class="fill-row">
                                <span class="num when">{{ clock(t.traded_at) }}</span>
                                <span class="who">
                                    <span class="pill" :class="t.side === 'buy' ? 'p-b' : 'p-s'">{{
                                        t.side.toUpperCase()
                                    }}</span>
                                    <span class="fill-name">{{
                                        prettyName(t.name) || t.symbol
                                    }}</span>
                                    <span v-if="t.name && t.name !== t.symbol" class="sym">{{
                                        t.symbol
                                    }}</span>
                                </span>
                                <span class="num price">{{ money(t.price) }}</span>
                                <span class="num qty">{{ units(t.qty) }}</span>
                                <b class="num">{{ money(t.qty * t.price) }}</b>
                            </div>
                        </template>
                    </div>
                </section>

                <section class="panel">
                    <div class="panel-head">
                        <h2>Holdings</h2>
                        <div class="mseg" role="group" aria-label="Filter holdings">
                            <button
                                type="button"
                                :class="{ on: filter === 'all' }"
                                :aria-pressed="filter === 'all'"
                                @click="filter = 'all'"
                            >
                                All {{ positions.length }}
                            </button>
                            <button
                                type="button"
                                :class="{ on: filter === 'stock' }"
                                :aria-pressed="filter === 'stock'"
                                @click="filter = 'stock'"
                            >
                                Stocks {{ stocks.length }}
                            </button>
                            <button
                                type="button"
                                :class="{ on: filter === 'fund' }"
                                :aria-pressed="filter === 'fund'"
                                @click="filter = 'fund'"
                            >
                                Funds {{ funds.length }}
                            </button>
                        </div>
                    </div>

                    <RouterLink
                        v-for="p in shown"
                        :key="p.id"
                        class="bk-row"
                        :to="`/i/${encodeURIComponent(p.symbol)}`"
                    >
                        <div class="bk-who">
                            <div class="bk-name">
                                <span class="bk-title">{{ prettyName(p.name) || p.symbol }}</span>
                                <span class="tag" :class="{ fund: p.class !== 'stock' }">{{
                                    p.class === "stock" ? "STOCK" : "FUND"
                                }}</span>
                            </div>
                            <div class="bk-meta">{{ holdingMeta(p) }}</div>
                        </div>
                        <span class="bk-tape">
                            <svg
                                v-if="pointsOf(p)"
                                class="bk-spark"
                                :class="dirOf(p)"
                                viewBox="0 0 110 30"
                                preserveAspectRatio="none"
                                aria-hidden="true"
                            >
                                <polyline
                                    :points="tapePoints(pointsOf(p))"
                                    fill="none"
                                    stroke="currentColor"
                                    stroke-width="1.7"
                                    stroke-linecap="round"
                                    stroke-linejoin="round"
                                    vector-effect="non-scaling-stroke"
                                />
                            </svg>
                            <span v-else class="bk-notape" aria-hidden="true">
                                <i></i>no tape
                            </span>
                        </span>
                        <svg
                            class="bk-trend"
                            :class="dirOf(p)"
                            viewBox="0 0 24 24"
                            fill="none"
                            stroke="currentColor"
                            stroke-width="2"
                            stroke-linecap="round"
                            stroke-linejoin="round"
                            aria-hidden="true"
                        >
                            <template v-if="dirOf(p) === 'up'">
                                <path d="M7 17 17 7" />
                                <path d="M7 7h10v10" />
                            </template>
                            <template v-else-if="dirOf(p) === 'down'">
                                <path d="M7 7l10 10" />
                                <path d="M17 7v10H7" />
                            </template>
                            <path v-else d="M5 12h14" />
                        </svg>
                        <div class="bk-val">
                            <b class="num">{{ money(p.value ?? p.qty * p.avg_cost) }}</b>
                            <span v-if="p.value === null" class="muted">—</span>
                            <template v-else>
                                <span class="num" :class="holdingPnl(p) >= 0 ? 'up' : 'down'">{{
                                    signed(holdingPnl(p))
                                }}</span>
                                <span class="num gap" :class="holdingPnl(p) >= 0 ? 'up' : 'down'"
                                    >{{ signed(holdingPct(p), 1) }}%</span
                                >
                            </template>
                        </div>
                        <ChevronRight
                            class="bk-chev"
                            :size="16"
                            :stroke-width="1.75"
                            aria-hidden="true"
                        />
                    </RouterLink>

                    <AppEmpty
                        v-if="!shown.length"
                        compact
                        :icon="Wallet"
                        :text="
                            positions.length
                                ? 'Nothing in this filter.'
                                : 'Nothing here yet — add an instrument above.'
                        "
                    />
                </section>
            </template>

            <template v-else-if="isIpo">
                <IpoPanel ref="ipoPanel" :add="addSymbol" :manual="addName" @changed="loadWatch" />
            </template>

            <template v-else>
                <section v-if="freshRows.length" class="panel fresh-panel">
                    <div class="panel-head">
                        <h2>Freshly listed</h2>
                        <span class="r"
                            >{{ freshRows.length }} in first week · priced every minute</span
                        >
                    </div>
                    <div class="wtab-wrap">
                        <table class="wtab">
                            <colgroup>
                                <col />
                                <col style="width: 96px" />
                                <col style="width: 150px" />
                                <col style="width: 110px" />
                            </colgroup>
                            <thead>
                                <tr>
                                    <th scope="col">Stock</th>
                                    <th scope="col" class="num">Price</th>
                                    <th scope="col" class="num">Change</th>
                                    <th scope="col" class="num">IPO band</th>
                                </tr>
                            </thead>
                            <tbody>
                                <tr
                                    v-for="r in freshRows"
                                    :key="r.symbol"
                                    class="wrow"
                                    tabindex="0"
                                    role="link"
                                    :aria-label="`${prettyName(r.name)}, open the stock page`"
                                    @click="openFresh(r)"
                                    @keydown.enter="openFresh(r)"
                                    @keydown.space.prevent="openFresh(r)"
                                >
                                    <td class="nm">
                                        <div class="nm-line">
                                            <div class="nm-id">
                                                <span class="nm-name">{{
                                                    prettyName(r.name)
                                                }}</span>
                                                <span class="tk"
                                                    >{{ shortSymbol(r.symbol) }} ·
                                                    {{ listedLabel(r.days) }}</span
                                                >
                                            </div>
                                            <svg
                                                v-if="r.tape && r.tape.length > 1"
                                                class="spark"
                                                :class="dirOfTape(r.tape)"
                                                viewBox="0 0 110 30"
                                                preserveAspectRatio="none"
                                                aria-hidden="true"
                                            >
                                                <polyline
                                                    :points="tapePoints(r.tape)"
                                                    fill="none"
                                                    stroke="currentColor"
                                                    stroke-width="1.7"
                                                    stroke-linecap="round"
                                                    stroke-linejoin="round"
                                                    vector-effect="non-scaling-stroke"
                                                />
                                            </svg>
                                        </div>
                                    </td>
                                    <td class="num">{{ money(r.price) }}</td>
                                    <td class="num fresh-chg">
                                        <span :class="r.change >= 0 ? 'up' : 'down'">{{
                                            signed(r.change)
                                        }}</span>
                                        <small :class="r.change >= 0 ? 'up' : 'down'">{{
                                            pctText(r.change_pct)
                                        }}</small>
                                    </td>
                                    <td class="num">{{ bandText(r) }}</td>
                                </tr>
                            </tbody>
                        </table>
                    </div>
                </section>

                <section class="panel watch-panel">
                    <div class="panel-head">
                        <h2>Stocks</h2>
                        <span class="r"
                            >{{ watchTotal }} {{ watchTotal === 1 ? "name" : "names" }}</span
                        >
                    </div>
                    <div class="wtab-wrap">
                        <table class="wtab">
                            <colgroup>
                                <col />
                                <col style="width: 92px" />
                                <col style="width: 118px" />
                                <col style="width: 108px" />
                                <col style="width: 68px" />
                                <col style="width: 56px" />
                            </colgroup>
                            <thead>
                                <tr>
                                    <th scope="col">Stock</th>
                                    <th scope="col" class="num">Fell</th>
                                    <th scope="col">State</th>
                                    <th scope="col">Added by</th>
                                    <th scope="col" class="num">Lease</th>
                                    <th scope="col"><span class="sr">Remove</span></th>
                                </tr>
                            </thead>
                            <tbody>
                                <tr
                                    v-for="r in watchRows"
                                    :key="r.id"
                                    class="wrow"
                                    @click="openWatch(r)"
                                >
                                    <td class="nm">
                                        <div class="nm-line">
                                            <div class="nm-id">
                                                <RouterLink
                                                    class="nm-name"
                                                    :to="`/i/${encodeURIComponent(r.symbol)}`"
                                                    @click.stop
                                                    >{{ prettyName(r.name) }}</RouterLink
                                                >
                                                <span class="tk"
                                                    >{{ shortSymbol(r.symbol)
                                                    }}<template v-if="r.sessions !== null">
                                                        · {{ r.sessions }} sessions</template
                                                    ></span
                                                >
                                            </div>
                                            <svg
                                                v-if="r.tape && r.tape.length > 1"
                                                class="spark"
                                                :class="dirOfTape(r.tape)"
                                                viewBox="0 0 110 30"
                                                preserveAspectRatio="none"
                                                aria-hidden="true"
                                            >
                                                <polyline
                                                    :points="tapePoints(r.tape)"
                                                    fill="none"
                                                    stroke="currentColor"
                                                    stroke-width="1.7"
                                                    stroke-linecap="round"
                                                    stroke-linejoin="round"
                                                    vector-effect="non-scaling-stroke"
                                                />
                                            </svg>
                                        </div>
                                    </td>
                                    <td class="num fell">{{ fellText(r) }}</td>
                                    <td>
                                        <span class="pill" :class="stateClass(r.state)">{{
                                            stateLabel(r.state)
                                        }}</span>
                                    </td>
                                    <td>
                                        <span class="who" :class="r.added_by">{{
                                            r.added_by === "model" ? "Model" : "You"
                                        }}</span>
                                    </td>
                                    <td class="num">{{ r.lease }}</td>
                                    <td class="rowact">
                                        <button
                                            class="del"
                                            type="button"
                                            :aria-label="`Remove ${prettyName(r.name)} from watching`"
                                            @click.stop="removeWatch(r)"
                                        >
                                            <Trash2
                                                :size="14"
                                                :stroke-width="1.75"
                                                aria-hidden="true"
                                            />
                                        </button>
                                    </td>
                                </tr>
                            </tbody>
                        </table>
                        <p v-if="!watchRows.length" class="empty-note">
                            {{
                                busy
                                    ? "Reading watched names…"
                                    : watchBy
                                      ? "No watched stock in this filter."
                                      : "No stock is being watched yet."
                            }}
                        </p>
                        <AppPager
                            v-if="watchTotal"
                            :offset="watchOffset"
                            :limit="watchLimit"
                            :total="watchTotal"
                            unit="Names"
                            :note="watchBy ? 'filtered' : 'newest first'"
                            @page="watchPage"
                            @size="watchSize"
                        />
                    </div>
                </section>
            </template>
        </template>
        <p v-else class="empty-note">Reading the book…</p>
    </div>
</template>

<style scoped>
.spin {
    animation: spin 0.9s linear infinite;
}
@keyframes spin {
    to {
        transform: rotate(360deg);
    }
}
@media (prefers-reduced-motion: reduce) {
    .spin {
        animation: none;
    }
}
.bk-seg {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-top: 10px;
}
/* statement */
.statement {
    display: grid;
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
    background: var(--paper-raised);
    border: 1px solid var(--rule-subtle);
    border-radius: var(--radius-card);
    overflow: hidden;
    margin-bottom: 14px;
    box-shadow: var(--shadow-card);
}
.slead {
    padding: 22px 24px 18px;
    border-right: 1px solid var(--rule-subtle);
}
.giant {
    font-size: 44px;
    letter-spacing: -0.045em;
    line-height: 1.05;
    font-weight: 500;
    margin-top: 4px;
}
.delta {
    font-size: 13px;
    margin-top: 5px;
}
.delta .hint {
    margin-left: 8px;
    font-family: var(--font-form);
    color: var(--ink-tertiary);
}
.alloc {
    display: flex;
    height: 12px;
    border-radius: 6px;
    overflow: hidden;
    margin: 18px 0 9px;
    background: var(--paper-inset);
}
.alloc i {
    display: block;
    height: 100%;
}
.alloc .stocks,
.sw.stocks {
    background: var(--ink);
}
.alloc .funds,
.sw.funds {
    background: var(--fund);
}
.legend {
    display: flex;
    gap: 18px;
    font-size: 11px;
    color: var(--ink-secondary);
    flex-wrap: wrap;
}
.legend b {
    font-family: var(--font-ledger);
    color: var(--ink);
    font-weight: 500;
}
.sw {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    display: inline-block;
    margin-right: 6px;
}
.smeta {
    display: grid;
    grid-template-columns: 1fr 1fr;
}
.smeta > div {
    padding: 15px 22px;
    border-bottom: 1px solid var(--rule-subtle);
}
.smeta > div:nth-child(odd) {
    border-right: 1px solid var(--rule-subtle);
}
.smeta > div:nth-child(n + 3) {
    border-bottom: 0;
}
.smeta span {
    display: block;
    font-size: 9.5px;
    letter-spacing: 0.11em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
    font-weight: 700;
}
.smeta b {
    font-size: 15px;
    font-weight: 500;
}
.up {
    color: var(--green);
}
.down {
    color: var(--stamp-oxide);
}

/* recent fills */
.sym {
    font-family: var(--font-ledger);
    font-size: 10.5px;
    color: var(--ink-tertiary);
    margin-left: 6px;
}
.fill-day {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 9px 14px 3px;
}
.fill-day:first-child {
    padding-top: 2px;
}
.fill-day b {
    font-size: 8.5px;
    font-weight: 700;
    letter-spacing: 0.12em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
}
.fill-day i {
    flex: 1;
    border-top: 1px solid var(--rule-subtle);
}
.fill-row {
    display: grid;
    grid-template-columns: 50px minmax(0, 1fr) 36px 82px;
    gap: 9px;
    align-items: center;
    padding: 7px 14px;
    border-top: 1px dotted var(--rule-subtle);
    font-size: 11.5px;
}
.fill-row > b {
    text-align: right;
    white-space: nowrap;
}
.fill-row .price {
    display: none;
}
.fill-day + .fill-row {
    border-top: 0;
}
.fill-row .qty {
    text-align: right;
    color: var(--ink-secondary);
}
.fill-row .who {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
}
.fill-row .fill-name {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
}
.fill-row .who .sym {
    margin-left: auto;
}
.fill-row .when {
    color: var(--ink-tertiary);
}

/* holdings */
.bk-row {
    display: grid;
    grid-template-columns: minmax(0, 1.6fr) 120px 158px 18px;
    gap: 18px;
    align-items: center;
    padding: 13px 16px;
    border-top: 1px solid var(--rule-subtle);
    text-decoration: none;
    color: inherit;
}
.bk-tape {
    display: flex;
    align-items: center;
    justify-self: start;
    width: 110px;
    height: 30px;
}
.bk-notape {
    display: flex;
    align-items: center;
    gap: 7px;
    width: 110px;
    font-size: 8.5px;
    font-weight: 500;
    letter-spacing: 0.07em;
    text-transform: uppercase;
    color: var(--ink-muted);
}
.bk-notape i {
    flex: 1;
    border-top: 1.5px dotted var(--ink-muted);
    opacity: 0.55;
}
.bk-spark {
    width: 110px;
    height: 30px;
}
.bk-spark.up,
.bk-trend.up {
    color: var(--green);
}
.bk-spark.down,
.bk-trend.down {
    color: var(--stamp-oxide);
}
.bk-trend {
    display: none;
    width: 16px;
    height: 16px;
    color: var(--ink-muted);
}
.bk-row:hover,
.bk-row:focus-visible {
    background: var(--paper);
}
.bk-name {
    font-weight: 640;
    font-size: 13.5px;
    display: flex;
    align-items: center;
    gap: 8px;
}
.bk-title {
    min-width: 0;
}
.bk-meta {
    font-size: 11px;
    color: var(--ink-tertiary);
    margin-top: 2px;
}
.bk-val {
    text-align: right;
    white-space: nowrap;
}
.bk-val b {
    display: block;
    font-size: 14px;
    font-weight: 500;
}
.bk-val span {
    font-size: 10.5px;
}
.bk-val .gap {
    margin-left: 5px;
}
.bk-val .muted {
    color: var(--ink-muted);
    font-family: var(--font-ledger);
    font-size: 11px;
}
.bk-chev {
    color: var(--ink-tertiary);
}

/* watching */
.watch-panel .wtab-wrap,
.fresh-panel .wtab-wrap {
    overflow-x: auto;
}
.fresh-chg small {
    margin-left: 6px;
    font-size: 10.5px;
}
.wtab {
    width: 100%;
    border-collapse: collapse;
    font-size: 12.5px;
    table-layout: fixed;
}
.wtab th {
    text-align: left;
    font-size: 9.5px;
    letter-spacing: 0.09em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
    font-weight: 700;
    padding: 8px 16px;
    background: var(--paper-soft);
    white-space: nowrap;
}
.wtab td {
    padding: 10px 16px;
    border-top: 1px solid var(--rule-subtle);
    vertical-align: middle;
    overflow-wrap: anywhere;
}
.wtab th.num,
.wtab td.num {
    text-align: right;
    font-family: var(--font-ledger);
    font-variant-numeric: tabular-nums;
}
.wtab td.num {
    white-space: nowrap;
}
.nm-line {
    display: flex;
    align-items: center;
    gap: 18px;
}
.nm-id {
    min-width: 0;
    flex: 1;
}
.nm-name {
    color: var(--ink);
    font-weight: 600;
}
.nm-line .tk {
    display: block;
    font-family: var(--font-ledger);
    font-size: 10px;
    color: var(--ink-tertiary);
    margin-top: 2px;
}
.spark {
    display: block;
    width: 110px;
    height: 30px;
    flex: none;
    margin-left: auto;
}
.spark.up {
    color: var(--green);
}
.spark.down {
    color: var(--stamp-oxide);
}
.fell {
    color: var(--stamp-oxide);
}
.who {
    font-size: 9.5px;
    letter-spacing: 0.09em;
    text-transform: uppercase;
    font-weight: 700;
    padding: 2px 7px;
    border-radius: var(--radius-stamp);
    white-space: nowrap;
}
.who.model {
    background: var(--stamp-graphite-bg);
    color: var(--stamp-graphite);
}
.who.user {
    background: var(--paper-inset);
    color: var(--ink-secondary);
}
.wrow {
    cursor: pointer;
}
.wrow:hover,
.wrow:focus-visible {
    background: var(--paper-soft);
}
.rowact {
    width: 1%;
    white-space: nowrap;
}
.del {
    display: inline-grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border: 0;
    border-radius: 50%;
    background: none;
    color: var(--ink-muted);
    cursor: pointer;
    opacity: 0;
}
.wrow:hover .del,
.del:focus-visible {
    opacity: 1;
    color: var(--stamp-oxide);
}
.del:hover {
    background: var(--stamp-oxide-bg);
}
.sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
}

@media (max-width: 900px) {
    .wtab th:nth-child(4),
    .wtab td:nth-child(4),
    .wtab th:nth-child(5),
    .wtab td:nth-child(5) {
        display: none;
    }
    .bk-refresh {
        min-width: 38px;
        justify-content: center;
    }
    .pg.watching .pg-title {
        padding-right: 0;
    }
    .pg.watching .pg-side {
        position: static;
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 10px;
        margin-top: 4px;
    }
    .pg.watching .pg-acts {
        order: 0;
        margin-bottom: 0;
    }
    .wtab {
        table-layout: auto;
    }
    .wtab colgroup {
        display: none;
    }
    .wtab th,
    .wtab td {
        padding: 10px 12px;
    }
    .spark {
        display: none;
    }
    .del {
        opacity: 1;
    }
}
.empty-note {
    padding: 18px 14px;
    margin: 0;
    text-align: center;
    font-size: 12px;
    color: var(--ink-tertiary);
}

/* the review queue, in one line under the statement */
.pending-strip {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 14px;
    padding: 10px 14px;
    background: var(--brand-soft);
    border-radius: var(--radius-sm);
    text-decoration: none;
    color: var(--ink);
    font-size: 12px;
}
.pending-strip b {
    font-weight: 650;
}
.pending-strip .hint {
    margin-left: auto;
    color: var(--brand);
}
.pending-strip svg {
    color: var(--brand);
}
.free-mobile {
    display: none;
}
.desk-only {
    display: inline;
}

@media (min-width: 901px) {
    .fill-day {
        padding: 16px 18px 5px;
    }
    .fill-row {
        grid-template-columns: 64px minmax(0, 1fr) 110px 92px 132px;
        gap: 14px;
        padding: 11px 18px;
        font-size: 13px;
    }
    .fill-row .price {
        display: block;
        text-align: right;
        color: var(--ink-secondary);
    }
    .fill-row:hover {
        background: var(--paper-soft);
    }
}

@media (max-width: 900px) {
    .fill-row .who .sym {
        display: none;
    }
    .pg-top {
        position: relative;
        flex-direction: column;
        align-items: stretch;
        gap: 8px;
    }
    .pg-side {
        position: absolute;
        top: 0;
        right: 0;
    }
    .pg .pg-eyebrow,
    .pg .pg-sub {
        display: none;
    }
    .pg .pg-title {
        font-size: 26px;
        margin: 0;
        padding-right: 84px;
    }
    .only-desk {
        display: none;
    }
    .desk-only {
        display: none;
    }
    .statement {
        order: 2;
    }
    .pg-acts {
        order: 3;
        justify-content: flex-end;
        margin-bottom: 12px;
    }
    .pg-acts .d-btn {
        min-width: 38px;
        justify-content: center;
    }
    .pending-strip {
        padding: 10px 12px;
        font-size: 11.5px;
    }
    .free-mobile {
        display: inline;
    }
    .smeta > div {
        padding: 11px 14px;
    }
    .smeta b {
        font-size: 13.5px;
    }
    .statement {
        grid-template-columns: minmax(0, 1fr);
    }
    .slead {
        padding: 14px 14px 12px;
        border-right: 0;
    }
    .giant {
        font-size: 34px;
        margin-top: 2px;
    }
    .delta {
        font-size: 11.5px;
    }
    .alloc {
        margin: 10px 0 8px;
        height: 10px;
    }
    .legend {
        gap: 14px;
        font-size: 10.5px;
    }
    .statement {
        margin-bottom: 10px;
    }
    .fill-list {
        display: block;
    }
    .bk-row {
        grid-template-columns: minmax(0, 1fr) 16px 104px;
        gap: 8px;
        padding: 11px 14px;
    }
    .bk-tape {
        display: none;
    }
    .bk-trend {
        display: block;
    }
    .bk-chev {
        display: none;
    }
    .bk-name {
        font-size: 12.5px;
        align-items: flex-start;
    }
    .bk-name .tag {
        margin-top: 1px;
    }
}
.srow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 9px 14px;
    border-top: 1px solid var(--rule-subtle);
    font-size: 11.5px;
}
.srow:first-of-type {
    border-top: 0;
}
.swho {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
}
.swho b {
    font-weight: 600;
}
.sconf {
    padding: 1px 7px;
    border: 1px solid var(--rule);
    border-radius: var(--radius-pill);
    font-size: 9.5px;
    font-style: normal;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
}
.swhy {
    color: var(--ink-secondary);
}
.sacts {
    display: flex;
    gap: 6px;
    flex: none;
}
</style>
