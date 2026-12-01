<script setup lang="ts">
/**
 * The review queue: every decision in its own tab, beside the book it would change. Horizon and
 * status are filters on the endpoint — the server pages the queue, counts what is behind each tab
 * and answers 304 while nothing changed. A plan is one `plan_id`, and every leg posts together.
 *
 * Each card quotes the purse its own horizon would spend from: a fund plan spends the fund purse
 * whatever the tab says.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { api, type DecisionPage, type Mode, type SignalRow } from "../api";
import { money, histDate } from "../format";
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

const PAGE = 25;

const page = ref<DecisionPage | null>(null);
const rows = ref<SignalRow[]>([]);
const error = ref("");
const loaded = ref(false);
const more = ref(false);
const horizon = ref<Horizon>("all");
const status = ref<Status>("pending");
let cursor: string | null = null;
let etag: string | null = null;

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

const counts = computed<Record<Status, number>>(
    () => page.value?.counts ?? { pending: 0, approved: 0, rejected: 0 },
);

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

/** The first page, after a filter change. A filter is a different question, so it asks again. */
async function load(): Promise<void> {
    cursor = null;
    etag = null;
    try {
        const res = await api.decisions({
            status: status.value,
            mode: horizon.value,
            limit: PAGE,
        });
        const data = res.data!;
        page.value = data;
        etag = res.etag ?? null;
        rows.value = data.rows;
        cursor = data.next_cursor;
        error.value = "";
    } catch (e) {
        error.value = String(e);
    } finally {
        loaded.value = true;
    }
}

/** The quiet poll: the same question again, answered 304 when nothing moved. */
async function refresh(): Promise<void> {
    if (rows.value.length > PAGE) return;
    try {
        const res = await api.decisions({
            status: status.value,
            mode: horizon.value,
            limit: PAGE,
            etag,
        });
        if (res.notModified) return;
        const data = res.data!;
        page.value = data;
        etag = res.etag ?? null;
        rows.value = data.rows;
        cursor = data.next_cursor;
        error.value = "";
    } catch (e) {
        error.value = String(e);
    }
}

async function loadMore(): Promise<void> {
    if (!cursor || more.value) return;
    more.value = true;
    try {
        const res = await api.decisions({
            status: status.value,
            mode: horizon.value,
            limit: PAGE,
            cursor,
        });
        const data = res.data!;
        page.value = data;
        rows.value = [...rows.value, ...data.rows];
        cursor = data.next_cursor;
        error.value = "";
    } catch (e) {
        error.value = String(e);
    } finally {
        more.value = false;
    }
}

watch([horizon, status], () => {
    loaded.value = false;
    void load();
});

let timer: number | undefined;
onMounted(async () => {
    await load();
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
                <h1 class="pg-title">Decisions</h1>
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
            <span class="filters-note">A plan is one decision; every leg posts together</span>
        </div>

        <DecisionCard
            v-for="d in shown"
            :key="d.key"
            :legs="d.legs"
            :plan="d.plan"
            :mode="d.mode"
            :free="freeFor(d)"
            @reload="load()"
        />

        <div v-if="cursor" class="more-row">
            <button class="d-btn d-btn-sm" type="button" :disabled="more" @click="loadMore()">
                {{ more ? "Loading…" : "Load older" }}
            </button>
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
.more-row {
    display: flex;
    justify-content: center;
    padding: 16px 0 4px;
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
