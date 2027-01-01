<script setup lang="ts">
/**
 * The review queue: every decision in its own tab, beside the book it would change. Horizon and
 * status are filters on the endpoint — the server pages the queue, counts what is behind each tab
 * and answers 304 while nothing changed. A plan is one `plan_id`, and every leg posts together.
 *
 * Each card quotes the purse its own horizon would spend from: a fund plan spends the fund purse
 * whatever the tab says.
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { api, type DecisionPage, type Mode, type SignalRow, type WireSuggestion } from "../api";
import { money, histDate, prettyName } from "../format";
import { ClipboardList } from "lucide-vue-next";
import DecisionCard from "../components/DecisionCard.vue";
import AppEmpty from "../components/ui/AppEmpty.vue";

type Horizon = "all" | Mode;
type Status = "pending" | "approved" | "rejected";

interface Decision {
    key: string;
    legs: SignalRow[];
    mode: Mode;
    plan: boolean;
}

const page = ref<DecisionPage | null>(null);
const rows = ref<SignalRow[]>([]);
const error = ref("");
const loaded = ref(false);
const route = useRoute();
const horizon = ref<Horizon>(
    route.query.mode === "long" || route.query.mode === "trade" ? route.query.mode : "all",
);
const status = ref<Status>(
    route.query.status === "approved" || route.query.status === "rejected"
        ? route.query.status
        : "pending",
);
/** A suggestion a link opened the queue on: the first page starts at it and its card is marked. */
const focusId = ref<string | null>(
    typeof route.query.focus === "string" ? route.query.focus : null,
);
const limit = ref(25);
const pageIndex = ref(0);
/** Where each page starts and the cursor that fetches it; the cursor cannot go backwards. */
const marks = ref<{ cursor: string | null; start: number }[]>([{ cursor: null, start: 1 }]);
let etag: string | null = null;
let loadSeq = 0;

const HORIZONS: { id: Horizon; label: string }[] = [
    { id: "all", label: "All" },
    { id: "long", label: "Long" },
    { id: "trade", label: "Short" },
];

/** A plan's legs share one `plan_id`; the newest leg decides where the plan sits in the queue. */
function group(rows: SignalRow[]): Decision[] {
    const sorted = [...rows].sort((a, b) => (a.id < b.id ? 1 : -1));
    const plans = new Map<string, SignalRow[]>();
    for (const s of sorted) {
        if (s.plan_id) plans.set(s.plan_id, [...(plans.get(s.plan_id) ?? []), s]);
    }
    const out: Decision[] = [];
    const seen = new Set<string>();
    for (const s of sorted) {
        if (s.plan_id && plans.has(s.plan_id)) {
            if (seen.has(s.plan_id)) continue;
            seen.add(s.plan_id);
            const legs = [...plans.get(s.plan_id)!].sort(
                (a, b) => (a.action === "SELL" ? -1 : 1) - (b.action === "SELL" ? -1 : 1),
            );
            out.push({ key: s.plan_id, legs, mode: legs[0].mode, plan: true });
            continue;
        }
        out.push({ key: s.id, legs: [s], mode: s.mode, plan: false });
    }
    return out;
}

const shown = computed(() => group(rows.value));

const focusedKey = computed(() => {
    const id = focusId.value;
    if (!id) return null;
    return shown.value.find((d) => d.legs.some((l) => l.id === id))?.key ?? null;
});

async function revealFocus(): Promise<void> {
    if (!focusedKey.value) return;
    await nextTick();
    document.querySelector(".decision.focused")?.scrollIntoView({ block: "center" });
}

const counts = computed<Record<Status, number>>(
    () => page.value?.counts ?? { pending: 0, approved: 0, rejected: 0 },
);

/** The wire's pending watches are suggestions too, and this is where a pending thing is decided. */
const suggestions = ref<WireSuggestion[]>([]);
const suggestionBusy = ref(false);

async function loadSuggestions(): Promise<void> {
    try {
        suggestions.value = (await api.wire()).suggestions;
    } catch {
        suggestions.value = [];
    }
}

async function decideSuggestion(s: WireSuggestion, approve: boolean): Promise<void> {
    if (suggestionBusy.value) return;
    suggestionBusy.value = true;
    try {
        if (approve) await api.approveSuggestion(s.id);
        else await api.rejectSuggestion(s.id);
        await loadSuggestions();
    } catch (e) {
        error.value = String(e);
    } finally {
        suggestionBusy.value = false;
    }
}

const total = computed(() => counts.value[status.value]);

const rangeText = computed(() => {
    if (!rows.value.length) return "0 of 0";
    const start = marks.value[pageIndex.value]?.start ?? 1;
    return `Showing ${start}–${start + rows.value.length - 1} of ${total.value}`;
});

const sub = computed(() => {
    if (!loaded.value) return "Reading the queue…";
    const n = counts.value.pending;
    return n === 0
        ? "Nothing is waiting on you"
        : `${n} waiting · ${money(page.value?.needed ?? 0)} needed`;
});

const isFundDecision = (d: Decision): boolean =>
    d.legs[0].plan_scope === "fund" || d.legs[0].class === "mutual_fund";

const freeFor = (d: Decision): number => {
    const a = page.value?.available;
    if (!a) return 0;
    return isFundDecision(d) ? a.fund : d.mode === "trade" ? a.trade : a.stock;
};

const FILTERS: { id: Status; label: string }[] = [
    { id: "pending", label: "Pending" },
    { id: "approved", label: "Approved" },
    { id: "rejected", label: "Rejected" },
];

const PURSE_LABEL: Record<string, string> = {
    stock: "long-term stocks",
    mf: "mutual funds",
    trade: "short-term",
};

/** Each purse has its own window; the band names only the ones this tab shows, with its end date. */
const pausedPurses = computed<{ id: string; label: string; to: string }[]>(() => {
    const pause = page.value?.pause;
    if (!pause?.active) return [];
    const order: ("stock" | "mf" | "trade")[] =
        horizon.value === "trade"
            ? ["trade"]
            : horizon.value === "long"
              ? ["stock", "mf"]
              : ["stock", "mf", "trade"];
    return order
        .filter((p) => pause.purses?.[p]?.active)
        .map((p) => ({ id: p, label: PURSE_LABEL[p], to: pause.purses[p].to }));
});

const emptyText = computed(() =>
    status.value === "pending"
        ? "Nothing under review. The next run writes its plan here."
        : status.value === "approved"
          ? "Nothing approved yet."
          : "Nothing rejected yet.",
);

/** A filter is a different question, so it starts a new cursor chain at page one. */
function reset(): void {
    marks.value = [{ cursor: null, start: 1 }];
    focusId.value = null;
    etag = null;
    loaded.value = false;
    void load(0);
}

async function load(index = pageIndex.value): Promise<void> {
    const mark = marks.value[index];
    if (!mark) return;
    const seq = ++loadSeq;
    pageIndex.value = index;
    try {
        const res = await api.decisions({
            status: status.value,
            mode: horizon.value,
            limit: limit.value,
            cursor: mark.cursor,
            etag: index === 0 ? etag : null,
            focus: index === 0 ? focusId.value : null,
        });
        if (seq !== loadSeq || res.notModified) return;
        const data = res.data!;
        page.value = data;
        rows.value = data.rows;
        if (index === 0) etag = res.etag ?? null;
        const next = marks.value.slice(0, index + 1);
        if (data.next_cursor) {
            next.push({ cursor: data.next_cursor, start: mark.start + data.rows.length });
        }
        marks.value = next;
        error.value = "";
        if (index === 0) void revealFocus();
    } catch (e) {
        if (seq === loadSeq) error.value = String(e);
    } finally {
        if (seq === loadSeq) loaded.value = true;
    }
}

function pageSize(size: string): void {
    limit.value = Number(size);
    reset();
}

function onAction(): void {
    focusId.value = null;
    void load();
}

/** The quiet poll: page one only, answered 304 when nothing moved. */
async function refresh(): Promise<void> {
    if (pageIndex.value !== 0) return;
    try {
        const res = await api.decisions({
            status: status.value,
            mode: horizon.value,
            limit: limit.value,
            etag,
            focus: focusId.value,
        });
        if (res.notModified) return;
        const data = res.data!;
        page.value = data;
        etag = res.etag ?? null;
        rows.value = data.rows;
        const next: { cursor: string | null; start: number }[] = [{ cursor: null, start: 1 }];
        if (data.next_cursor) {
            next.push({ cursor: data.next_cursor, start: 1 + data.rows.length });
        }
        marks.value = next;
        error.value = "";
    } catch (e) {
        error.value = String(e);
    }
}

watch([horizon, status], reset);

let timer: number | undefined;
onMounted(async () => {
    await load(0);
    await loadSuggestions();
    timer = window.setInterval(() => void refresh(), 60_000);
});
onBeforeUnmount(() => window.clearInterval(timer));
</script>

<template>
    <div class="pg">
        <div v-if="error" class="error-band">
            Something failed: {{ error }}
            <button class="d-btn d-btn-xs" type="button" @click="load()">Retry</button>
        </div>

        <header class="pg-top">
            <div>
                <div class="pg-eyebrow">Review queue</div>
                <h1 class="pg-title">Suggestions</h1>
                <div class="pg-sub">{{ sub }}</div>
            </div>
            <div class="pg-side">
                <div class="dseg" role="group" aria-label="Horizon">
                    <button
                        v-for="h in HORIZONS"
                        :key="h.id"
                        type="button"
                        :class="{ on: horizon === h.id }"
                        :aria-pressed="horizon === h.id"
                        @click="horizon = h.id"
                    >
                        {{ h.label }}
                    </button>
                </div>
            </div>
        </header>

        <div v-if="pausedPurses.length" class="pause-band">
            <b>Self-funded</b>
            <span>
                <template v-for="(p, i) in pausedPurses" :key="p.id">
                    <template v-if="i"> · </template>
                    {{ p.label }} until {{ histDate(p.to) }}
                </template>
                — no new money, a buy must be paid for by a sale.
                <template v-if="page?.pause.reason"> {{ page.pause.reason }}.</template>
            </span>
        </div>

        <div class="filters">
            <div class="dseg" role="group" aria-label="Status">
                <button
                    v-for="f in FILTERS"
                    :key="f.id"
                    type="button"
                    :class="{ on: status === f.id }"
                    :aria-pressed="status === f.id"
                    @click="status = f.id"
                >
                    {{ f.label }} {{ counts[f.id] }}
                </button>
            </div>
            <span class="filters-note">A plan is one suggestion; every leg posts together</span>
        </div>

        <section v-if="suggestions.length" class="panel">
            <div class="panel-head">
                <h2>Watches</h2>
                <span class="r">{{ suggestions.length }} pending · from the wire read</span>
            </div>
            <div v-for="s in suggestions" :key="s.id" class="srow">
                <div class="swho">
                    <b>{{ prettyName(s.name) }}</b>
                    <em class="sconf">{{ s.confidence }}</em>
                    <span class="swhy">{{ s.reason }}</span>
                </div>
                <div class="sacts">
                    <button
                        class="d-btn d-btn-xs"
                        type="button"
                        :disabled="suggestionBusy"
                        @click="decideSuggestion(s, false)"
                    >
                        Reject
                    </button>
                    <button
                        class="d-btn d-btn-xs d-btn-primary"
                        type="button"
                        :disabled="suggestionBusy"
                        @click="decideSuggestion(s, true)"
                    >
                        Approve
                    </button>
                </div>
            </div>
        </section>

        <DecisionCard
            v-for="d in shown"
            :key="d.key"
            :legs="d.legs"
            :plan="d.plan"
            :mode="d.mode"
            :free="freeFor(d)"
            :class="{ focused: d.key === focusedKey }"
            @reload="onAction"
        />

        <div v-if="rows.length && marks.length > 1" class="pager">
            <span>{{ rangeText }}</span>
            <span class="pg-right">
                <select
                    class="pg-size"
                    :value="String(limit)"
                    aria-label="Suggestions per page"
                    @change="pageSize(($event.target as HTMLSelectElement).value)"
                >
                    <option v-for="n in [25, 50, 100]" :key="n" :value="n">{{ n }}</option>
                </select>
                <button
                    class="d-btn d-btn-sm"
                    type="button"
                    :disabled="pageIndex === 0"
                    @click="load(pageIndex - 1)"
                >
                    Previous
                </button>
                <button
                    class="d-btn d-btn-sm"
                    type="button"
                    :disabled="!marks[pageIndex + 1]"
                    @click="load(pageIndex + 1)"
                >
                    Next
                </button>
            </span>
        </div>

        <AppEmpty
            v-if="loaded && !shown.length"
            class="panel"
            :icon="ClipboardList"
            :text="emptyText"
        />
    </div>
</template>

<style scoped>
.decision.focused {
    outline: 2px solid var(--rule-focus);
    outline-offset: 2px;
}
.srow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 9px 16px;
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
.filters {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    border: 1px solid var(--rule-subtle);
    border-radius: var(--radius-card);
    background: var(--paper-raised);
    padding: 8px 12px;
    margin-bottom: 14px;
}
.filters-note {
    margin-left: auto;
    font-size: 11px;
    color: var(--ink-tertiary);
}
.pause-band {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 10px;
    border: 1px solid var(--rule-subtle);
    border-left: 3px solid var(--stamp-amber);
    border-radius: var(--radius-card);
    background: var(--paper-raised);
    padding: 10px 14px;
    margin-bottom: 14px;
    font-size: 13px;
}
.pause-band b {
    font-weight: 600;
}
.pause-band span {
    color: var(--ink-secondary);
}
.pager {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    padding: 10px 16px;
    border-top: 1px solid var(--rule-subtle);
    background: var(--paper-soft);
    font-size: 11px;
    color: var(--ink-tertiary);
}
.pg-right {
    display: flex;
    align-items: center;
    gap: 6px;
}
.pg-size {
    min-height: 28px;
    padding: 2px 22px 2px 8px;
    font-family: var(--font-ledger);
    font-size: 11px;
    background-size: 10px 10px;
    background-position: right 6px center;
}
.empty-note {
    padding: 18px 14px;
    margin: 0;
    text-align: center;
    font-size: 12px;
    color: var(--ink-tertiary);
    box-shadow: none;
}
@media (max-width: 640px) {
    .filters {
        padding: 8px 10px;
    }
    .filters .dseg {
        display: flex;
        width: 100%;
    }
    .filters .dseg button {
        flex: 1;
        text-align: center;
        padding: 6px 8px;
        font-size: 11px;
    }
    .filters-note {
        display: none;
    }
    .pause-band {
        font-size: 12px;
        padding: 8px 12px;
    }
    .pg .pg-eyebrow {
        display: none;
    }
    .pg .pg-title {
        font-size: 26px;
        margin: 0;
    }
}
</style>
