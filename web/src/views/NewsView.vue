<script setup lang="ts">
/**
 * The India wire: one column, a day heading, a time, a headline that opens the publisher, and the
 * stocks the story names. Nothing is read in the app — the row is a door.
 */
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import { Newspaper } from "lucide-vue-next";
import { api, type NewsRow, type WireRead } from "../api";
import { clock } from "../format";
import AppEmpty from "../components/ui/AppEmpty.vue";

type Filter = "all" | "book" | "watching";
const FILTERS: { id: Filter; label: string }[] = [
    { id: "all", label: "All" },
    { id: "book", label: "In book" },
    { id: "watching", label: "Watching" },
];

const filter = ref<Filter>("all");
const wire = ref<WireRead | null>(null);
const wireBusy = ref(false);
const rows = ref<NewsRow[]>([]);
const total = ref(0);
const error = ref("");
const busy = ref(false);
let timer: number | undefined;

const PAGE = 40;

const named = computed(() => rows.value.filter((r) => r.links.length).length);
const more = computed(() => rows.value.length < total.value);

const groups = computed(() => {
    const out: { key: string; label: string; date: string; rows: NewsRow[] }[] = [];
    const today = new Date();
    const yesterday = new Date(today);
    yesterday.setDate(today.getDate() - 1);
    for (const r of rows.value) {
        const at = new Date(r.published_at);
        const key = at.toDateString();
        const label =
            key === today.toDateString()
                ? "Today"
                : key === yesterday.toDateString()
                  ? "Yesterday"
                  : at.toLocaleDateString("en-IN", { weekday: "long" });
        const date = at.toLocaleDateString("en-IN", { day: "2-digit", month: "long" });
        const last = out[out.length - 1];
        if (last && last.key === key) last.rows.push(r);
        else out.push({ key, label, date, rows: [r] });
    }
    return out;
});

async function load(reset = true): Promise<void> {
    busy.value = true;
    try {
        const offset = reset ? 0 : rows.value.length;
        const page = await api.news(filter.value, offset, PAGE);
        rows.value = reset ? page.rows : [...rows.value, ...page.rows];
        total.value = page.total;
        error.value = "";
    } catch (e) {
        error.value = String(e);
    } finally {
        busy.value = false;
    }
}

function setFilter(next: Filter): void {
    if (filter.value === next) return;
    filter.value = next;
    void load(true);
}

async function loadWire(): Promise<void> {
    try {
        wire.value = (await api.wire()).read;
    } catch {
        wire.value = null;
    }
}

async function readNow(): Promise<void> {
    wireBusy.value = true;
    try {
        await api.runNow("wire");
        await new Promise((r) => setTimeout(r, 2500));
        await loadWire();
    } catch (e) {
        error.value = String(e);
    } finally {
        wireBusy.value = false;
    }
}

onMounted(() => {
    void load(true);
    void loadWire();
    timer = window.setInterval(() => void load(true), 120_000);
});
onBeforeUnmount(() => window.clearInterval(timer));
</script>

<template>
    <div class="pg">
        <div v-if="error" class="error-band">
            Something failed: {{ error }}
            <button class="d-btn d-btn-xs" type="button" @click="load(true)">Retry</button>
        </div>

        <template v-else>
            <header class="pg-top">
                <div class="pg-main">
                    <div class="pg-eyebrow">News · India market</div>
                    <h1 class="pg-title">The wire</h1>
                    <div class="pg-sub">
                        {{ total }} {{ total === 1 ? "story" : "stories" }} in the last 7 days
                        <template v-if="named"> · {{ named }} on this page name a stock</template>
                    </div>
                </div>
                <div class="pg-side">
                    <div class="dseg" role="group" aria-label="Filter the wire">
                        <button
                            v-for="f in FILTERS"
                            :key="f.id"
                            type="button"
                            :class="{ on: filter === f.id }"
                            :aria-pressed="filter === f.id"
                            @click="setFilter(f.id)"
                        >
                            {{ f.label }}
                        </button>
                    </div>
                </div>
            </header>

            <section class="wire-read">
                <div class="wire-head">
                    <span class="risk" :class="wire ? `risk-${wire.risk}` : 'risk-calm'">{{
                        wire ? wire.risk : "no read yet"
                    }}</span>
                    <b>{{ wire ? `Wire read for ${wire.day}` : "The wire has not been read" }}</b>
                    <button
                        class="d-btn d-btn-xs"
                        type="button"
                        :disabled="wireBusy"
                        @click="readNow"
                    >
                        {{ wireBusy ? "Reading…" : "Read the wire now" }}
                    </button>
                </div>
                <p v-if="wire" class="wire-summary">{{ wire.summary }}</p>
                <div v-if="wire?.items?.length" class="wire-chips">
                    <RouterLink
                        v-for="it in wire.items"
                        :key="it.symbol"
                        :to="`/i/${it.symbol}`"
                        class="wchip"
                        :class="it.direction"
                        :title="it.why"
                    >
                        {{ it.symbol }} {{ it.direction }}
                    </RouterLink>
                </div>
            </section>

            <div class="wire">
                <template v-for="g in groups" :key="g.key">
                    <div class="day-head">
                        <b>{{ g.label }}</b><span>{{ g.date }}</span>
                    </div>
                    <article v-for="r in g.rows" :key="r.id" class="nx">
                        <time :datetime="r.published_at">{{ clock(r.published_at) }}</time>
                        <div>
                            <h3>
                                <a :href="r.url" target="_blank" rel="noreferrer">{{ r.title }}</a>
                            </h3>
                            <p v-if="r.body" class="desc">{{ r.body }}</p>
                            <p class="meta">
                                <span v-if="r.publisher" class="src">{{ r.publisher }}</span>
                                <RouterLink
                                    v-for="l in r.links"
                                    :key="l.symbol"
                                    class="chip"
                                    :class="{ book: l.in_book }"
                                    :to="`/i/${encodeURIComponent(l.symbol)}`"
                                    >{{ l.symbol.replace(/\.(NS|BO)$/, "") }}</RouterLink
                                >
                            </p>
                        </div>
                    </article>
                </template>

                <AppEmpty
                    v-if="!rows.length"
                    :icon="Newspaper"
                    :text="
                        busy
                            ? 'Reading the wire…'
                            : filter === 'all'
                              ? 'Nothing on the wire yet — the first poll fills it.'
                              : 'No story in this filter.'
                    "
                />

                <button
                    v-if="more"
                    class="d-btn d-btn-xs more"
                    type="button"
                    :disabled="busy"
                    @click="load(false)"
                >
                    {{ busy ? "Loading…" : "Load more" }}
                </button>
            </div>
        </template>
    </div>
</template>

<style scoped>
.wire {
    max-width: 980px;
}
.day-head {
    display: flex;
    align-items: baseline;
    gap: 10px;
    margin: 24px 0 2px;
}
.day-head b {
    font-size: 9.5px;
    letter-spacing: 0.13em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
    font-weight: 700;
}
.day-head span {
    font-size: 11px;
    color: var(--ink-muted);
}
.day-head::after {
    content: "";
    flex: 1;
    height: 1px;
    background: var(--rule-subtle);
    align-self: center;
}
.nx {
    display: grid;
    grid-template-columns: 44px minmax(0, 1fr);
    gap: 14px;
    padding: 12px 10px 12px 0;
    border-bottom: 1px solid var(--rule-subtle);
}
.nx:hover {
    background: var(--paper-soft);
}
.nx time {
    font-family: var(--font-ledger);
    font-size: 11px;
    color: var(--ink-muted);
    text-align: right;
    padding-top: 2px;
    font-variant-numeric: tabular-nums;
}
.nx h3 {
    margin: 0;
    font-size: 13.5px;
    font-weight: 500;
    line-height: 1.35;
    max-width: 74ch;
}
.nx h3 a {
    color: inherit;
    text-decoration: none;
}
.nx h3 a:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
}
.nx .desc {
    margin: 4px 0 0;
    font-size: 12px;
    line-height: 1.45;
    color: var(--ink-secondary);
    max-width: 74ch;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
}
.nx .meta {
    margin: 6px 0 0;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    font-size: 11px;
    color: var(--ink-tertiary);
}
.meta .src {
    white-space: nowrap;
}
.chip {
    font-family: var(--font-ledger);
    font-size: 10px;
    padding: 1px 6px;
    border-radius: var(--radius-stamp);
    background: var(--brand-soft);
    color: var(--brand);
    white-space: nowrap;
    text-decoration: none;
}
.chip:hover {
    text-decoration: underline;
}
.chip.book {
    background: var(--green-bg);
    color: var(--green);
}
.more {
    margin: 18px 0 4px;
}
@media (max-width: 900px) {
    .nx {
        grid-template-columns: 38px minmax(0, 1fr);
        gap: 10px;
    }
    .pg-top {
        flex-direction: column;
        align-items: stretch;
        gap: 10px;
    }
    .pg-side {
        align-self: flex-start;
    }
}
.wire-read {
    border: 1px solid var(--rule-subtle);
    border-radius: var(--radius-card);
    background: var(--paper-raised);
    padding: 12px 14px;
    margin-bottom: 14px;
}
.wire-head {
    display: flex;
    align-items: center;
    gap: 10px;
}
.wire-head b {
    font-size: 12.5px;
}
.wire-head .d-btn {
    margin-left: auto;
}
.risk {
    padding: 2px 8px;
    border: 1px solid var(--rule);
    border-radius: var(--radius-pill);
    font-size: 9.5px;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--ink-secondary);
}
.risk-watch {
    color: var(--ink);
    border-color: var(--rule-strong);
}
.risk-elevated {
    color: var(--stamp-oxide);
    border-color: var(--stamp-oxide);
}
.risk-severe {
    color: var(--paper-raised);
    background: var(--stamp-oxide);
    border-color: var(--stamp-oxide);
}
.wire-summary {
    margin: 8px 0 0;
    font-size: 11.5px;
    line-height: 1.5;
    color: var(--ink-secondary);
    white-space: pre-wrap;
}
.wire-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 8px;
}
.wchip {
    padding: 2px 8px;
    border: 1px solid var(--rule);
    border-radius: var(--radius-pill);
    font-size: 10.5px;
    color: var(--ink-secondary);
    text-decoration: none;
}
.wchip.up {
    color: var(--green);
    border-color: var(--green);
}
.wchip.down {
    color: var(--stamp-oxide);
    border-color: var(--stamp-oxide);
}
</style>
