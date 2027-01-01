<script setup lang="ts">
/**
 * The India wire: one column, a day heading, a time, a headline that opens the publisher, and the
 * stocks the story names. Nothing is read in the app — the row is a door.
 */
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import { Newspaper, Search } from "lucide-vue-next";
import { api, type Hit, type NewsLink, type NewsRow } from "../api";
import { clock, prettyName } from "../format";
import AppEmpty from "../components/ui/AppEmpty.vue";

type Filter = "all" | "book" | "watching";
const FILTERS: { id: Filter; label: string }[] = [
    { id: "all", label: "All" },
    { id: "book", label: "In book" },
    { id: "watching", label: "Watching" },
];

const filter = ref<Filter>("all");
const rows = ref<NewsRow[]>([]);
const total = ref(0);
const error = ref("");
const busy = ref(false);
let timer: number | undefined;
let loadSeq = 0;

const PAGE = 40;

const named = computed(() => rows.value.filter((r) => r.links.length).length);
const more = computed(() => rows.value.length < total.value);

const openId = ref<string | null>(null);
const query = ref("");
const hits = ref<Hit[]>([]);
const linkBusy = ref(false);
const linkFailure = ref("");
let linkTimer: number | undefined;

const bare = (symbol: string) => symbol.replace(/\.(NS|BO)$/, "");

function toggleLinks(r: NewsRow): void {
    openId.value = openId.value === r.id ? null : r.id;
    query.value = "";
    hits.value = [];
    linkFailure.value = "";
}

function onLinkSearch(): void {
    window.clearTimeout(linkTimer);
    linkTimer = window.setTimeout(() => void searchLinks(), 220);
}

async function searchLinks(): Promise<void> {
    const q = query.value.trim();
    if (q.length < 2) {
        hits.value = [];
        return;
    }
    try {
        const found = await api.search(q);
        hits.value = found
            .filter(
                (h) =>
                    h.class === "stock" &&
                    (h.venue === "NSE" || h.venue === "Bombay" || /\.(NS|BO)$/.test(h.code)),
            )
            .slice(0, 4);
    } catch {
        hits.value = [];
    }
}

async function addLink(r: NewsRow, hit: Hit): Promise<void> {
    if (linkBusy.value) return;
    linkBusy.value = true;
    linkFailure.value = "";
    try {
        r.links = (await api.addNewsLink(r.id, hit.code, hit.name)).links;
        query.value = "";
        hits.value = [];
    } catch (e) {
        linkFailure.value = String(e);
    } finally {
        linkBusy.value = false;
    }
}

async function removeLink(r: NewsRow, l: NewsLink): Promise<void> {
    if (linkBusy.value) return;
    linkBusy.value = true;
    linkFailure.value = "";
    try {
        r.links = (await api.removeNewsLink(r.id, l.symbol)).links;
    } catch (e) {
        linkFailure.value = String(e);
    } finally {
        linkBusy.value = false;
    }
}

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
    const seq = ++loadSeq;
    busy.value = true;
    try {
        const offset = reset ? 0 : rows.value.length;
        const page = await api.news(filter.value, offset, PAGE);
        if (seq !== loadSeq) return;
        rows.value = reset ? page.rows : [...rows.value, ...page.rows];
        total.value = page.total;
        error.value = "";
    } catch (e) {
        if (seq === loadSeq) error.value = String(e);
    } finally {
        if (seq === loadSeq) busy.value = false;
    }
}

function setFilter(next: Filter): void {
    if (filter.value === next) return;
    filter.value = next;
    void load(true);
}

onMounted(() => {
    void load(true);
    timer = window.setInterval(() => {
        if (!busy.value && rows.value.length <= PAGE) void load(true);
    }, 120_000);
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
                                <button
                                    class="chip-add"
                                    type="button"
                                    :aria-label="`Edit the stocks linked to ${r.title}`"
                                    :aria-expanded="openId === r.id"
                                    @click="toggleLinks(r)"
                                >
                                    +
                                </button>
                            </p>
                            <div v-if="openId === r.id" class="linkpop">
                                <p class="lhead">Linked</p>
                                <div v-for="l in r.links" :key="l.symbol" class="lrow">
                                    <span
                                        ><b>{{ prettyName(l.name) }}</b
                                        ><em
                                            >{{ bare(l.symbol)
                                            }}<template v-if="l.in_book">
                                                · in the book</template
                                            ></em
                                        ></span
                                    >
                                    <button
                                        type="button"
                                        class="lrm"
                                        :disabled="linkBusy"
                                        @click="removeLink(r, l)"
                                    >
                                        Remove
                                    </button>
                                </div>
                                <p v-if="!r.links.length" class="lnone">No stock linked yet.</p>
                                <p class="lhead">Add a stock</p>
                                <label class="lsearch">
                                    <Search :size="13" :stroke-width="2" aria-hidden="true" />
                                    <input
                                        v-model="query"
                                        type="search"
                                        autocomplete="off"
                                        placeholder="Name or symbol"
                                        aria-label="Search a stock to link"
                                        @input="onLinkSearch"
                                    />
                                </label>
                                <button
                                    v-for="h in hits"
                                    :key="h.code"
                                    type="button"
                                    class="lhit"
                                    :disabled="linkBusy"
                                    @click="addLink(r, h)"
                                >
                                    <span
                                        ><b>{{ prettyName(h.name) }}</b
                                        ><em>{{ bare(h.code) }}</em></span
                                    >
                                    <span class="lplus">Add</span>
                                </button>
                                <p v-if="linkFailure" class="lfail">{{ linkFailure }}</p>
                            </div>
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
.chip-add {
    font-family: var(--font-ledger);
    font-size: 10px;
    line-height: 1;
    padding: 2px 6px;
    border: 1px dashed var(--rule);
    border-radius: var(--radius-stamp);
    background: transparent;
    color: var(--ink-tertiary);
    cursor: pointer;
}
.chip-add:hover {
    color: var(--brand);
    border-color: var(--brand);
}
.nx {
    position: relative;
}
.linkpop {
    position: absolute;
    left: 76px;
    top: 64px;
    z-index: 20;
    width: 340px;
    max-width: calc(100vw - 80px);
    padding: 10px;
    border: 1px solid var(--rule);
    border-radius: var(--radius);
    background: var(--paper-raised);
    box-shadow: 0 18px 44px rgb(16 23 21 / 0.22);
}
.lhead {
    margin: 0 2px 4px;
    font-size: 9.5px;
    letter-spacing: 0.09em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
}
.lrow,
.lhit {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 8px;
    padding: 6px 8px;
    border-radius: 7px;
}
.lrow:hover,
.lhit:hover {
    background: var(--paper-soft);
}
.lrow b,
.lhit b {
    display: block;
    font-size: 12px;
    font-weight: 600;
}
.lrow em,
.lhit em {
    display: block;
    margin-top: 1px;
    font-style: normal;
    font-family: var(--font-ledger);
    font-size: 10px;
    color: var(--ink-tertiary);
}
.lrm {
    height: 24px;
    padding: 0 9px;
    border: 1px solid var(--rule);
    border-radius: 999px;
    background: var(--paper-raised);
    font: inherit;
    font-size: 10.5px;
    color: var(--stamp-oxide);
    cursor: pointer;
}
.lrm:hover {
    border-color: var(--stamp-oxide);
}
.lhit {
    width: 100%;
    border: 0;
    background: transparent;
    text-align: left;
    font: inherit;
    color: inherit;
    cursor: pointer;
}
.lplus {
    font-family: var(--font-ledger);
    font-size: 10px;
    color: var(--brand);
}
.lsearch {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 34px;
    margin: 6px 0 4px;
    padding: 0 10px;
    border: 1px solid var(--rule);
    border-radius: 999px;
    background: var(--paper-soft);
    color: var(--ink-tertiary);
}
.lsearch:focus-within {
    border-color: var(--rule-focus);
    outline: 2px solid var(--rule-focus);
    outline-offset: 1px;
}
.lsearch input {
    flex: 1;
    min-width: 0;
    border: 0;
    background: transparent;
    font: inherit;
    font-size: 12.5px;
    color: var(--ink);
}
.lnone,
.lfail {
    margin: 4px 2px;
    font-size: 11px;
    color: var(--ink-tertiary);
}
.lfail {
    color: var(--stamp-oxide);
}
.more {
    margin: 18px 0 4px;
}
@media (max-width: 900px) {
    .linkpop {
        left: 48px;
        right: 8px;
        width: auto;
        max-width: none;
    }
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
</style>
