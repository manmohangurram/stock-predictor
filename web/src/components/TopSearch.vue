<script setup lang="ts">
/**
 * The search that lives in the top bar. Choosing a result opens that stock's page; a name that is
 * not in the book is added to Watching on the way, which is the one place a new name enters.
 */
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { Search } from "lucide-vue-next";
import { useRouter } from "vue-router";
import { api, type Hit } from "../api";

const router = useRouter();
const open = ref(false);
const query = ref("");
const hits = ref<Hit[]>([]);
const active = ref(0);
const busy = ref(false);
const failure = ref("");
const watched = ref<Set<string>>(new Set());
const dialog = ref<HTMLDialogElement | null>(null);
const input = ref<HTMLInputElement | null>(null);
let timer: number | undefined;
let seq = 0;

const SHOWN = 8;

const indian = (h: Hit): boolean =>
    h.class === "mutual_fund" ||
    h.venue === "NSE" ||
    h.venue === "Bombay" ||
    /\.(NS|BO)$/.test(h.code);

const groups = computed(() => {
    const local = hits.value.filter(indian);
    return [
        { label: "Stocks", items: local.filter((h) => h.class !== "mutual_fund") },
        { label: "Mutual funds", items: local.filter((h) => h.class === "mutual_fund") },
    ].filter((g) => g.items.length);
});

const flat = computed(() => groups.value.flatMap((g) => g.items).slice(0, SHOWN));
const label = (h: Hit): string => (watched.value.has(h.code) ? "Watching" : "Watch");

async function show(): Promise<void> {
    open.value = true;
    query.value = "";
    hits.value = [];
    active.value = 0;
    failure.value = "";
    dialog.value?.showModal();
    requestAnimationFrame(() => input.value?.focus());
    try {
        const rows = await api.watchlist();
        watched.value = new Set(rows.map((r) => r.symbol));
    } catch {
        /* the label is a hint; the add still works */
    }
}

function close(): void {
    open.value = false;
    dialog.value?.close();
}

async function search(): Promise<void> {
    const q = query.value.trim();
    if (q.length < 2) {
        hits.value = [];
        return;
    }
    const mine = ++seq;
    try {
        const found = await api.search(q);
        if (mine === seq) {
            hits.value = found;
            active.value = 0;
        }
    } catch {
        if (mine === seq) hits.value = [];
    }
}

function onInput(): void {
    window.clearTimeout(timer);
    timer = window.setTimeout(() => void search(), 220);
}

async function openHit(hit: Hit | undefined): Promise<void> {
    if (!hit || busy.value) return;
    busy.value = true;
    failure.value = "";
    try {
        if (!watched.value.has(hit.code)) {
            try {
                await api.addWatch(hit.code, hit.name, hit.class);
            } catch (e) {
                // An active instrument is refused, and that is fine: its page is what we want.
                const text = String(e);
                if (!text.toLowerCase().includes("in the book")) throw e;
            }
        }
        close();
        await router.push(`/i/${encodeURIComponent(hit.code)}`);
    } catch (e) {
        failure.value = String(e);
    } finally {
        busy.value = false;
    }
}

function key(ev: KeyboardEvent): void {
    if (ev.key === "Escape") {
        ev.preventDefault();
        close();
    } else if (ev.key === "ArrowDown") {
        ev.preventDefault();
        active.value = Math.min(active.value + 1, flat.value.length - 1);
    } else if (ev.key === "ArrowUp") {
        ev.preventDefault();
        active.value = Math.max(active.value - 1, 0);
    } else if (ev.key === "Enter") {
        ev.preventDefault();
        void openHit(flat.value[active.value]);
    }
}

function onKeydown(ev: KeyboardEvent): void {
    const typing =
        (ev.target as HTMLElement | null)?.tagName?.match(/INPUT|TEXTAREA|SELECT/) !== null;
    if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === "k") {
        ev.preventDefault();
        void show();
    } else if (ev.key === "/" && !typing && !open.value) {
        ev.preventDefault();
        void show();
    }
}

onMounted(() => window.addEventListener("keydown", onKeydown));
onBeforeUnmount(() => window.removeEventListener("keydown", onKeydown));
</script>

<template>
    <button class="topsearch" type="button" aria-haspopup="dialog" @click="show">
        <Search :size="14" :stroke-width="1.75" aria-hidden="true" />
        <span>Search a stock…</span>
        <kbd>⌘K</kbd>
    </button>
    <button
        class="topsearch-btn icon-btn"
        type="button"
        aria-label="Search a stock"
        aria-haspopup="dialog"
        @click="show"
    >
        <Search :size="16" :stroke-width="1.75" aria-hidden="true" />
    </button>

    <dialog ref="dialog" class="add-dialog" @close="open = false">
        <div class="add-dialog-body">
            <div class="dlg-search">
                <input
                    ref="input"
                    type="search"
                    autocomplete="off"
                    aria-label="Search stocks and mutual funds"
                    placeholder="Infosys, INFY, 120503, Motilal Oswal Midcap…"
                    role="combobox"
                    aria-expanded="true"
                    aria-controls="results"
                    :value="query"
                    @input="
                        query = ($event.target as HTMLInputElement).value;
                        onInput();
                    "
                    @keydown="key"
                />
                <span class="kbd">esc</span>
            </div>
            <div
                id="results"
                class="results dlg-results"
                role="listbox"
                aria-label="Search results"
            >
                <template v-if="flat.length">
                    <template v-for="g in groups" :key="g.label">
                        <div class="dlg-group">{{ g.label }}</div>
                        <div
                            v-for="h in g.items"
                            :key="h.code"
                            class="dlg-opt watch-opt"
                            :class="{ sel: flat[active]?.code === h.code }"
                            role="option"
                            :aria-selected="flat[active]?.code === h.code"
                            tabindex="-1"
                            @click="openHit(h)"
                        >
                            <b>{{ h.name }}</b>
                            <span class="meta">{{ h.code }}</span>
                            <span class="state" :class="{ on: watched.has(h.code) }">{{
                                label(h)
                            }}</span>
                        </div>
                    </template>
                </template>
                <p v-else class="empty">
                    {{
                        query.trim().length >= 2
                            ? "Nothing matches that."
                            : "Type a name, a ticker, or an AMFI code."
                    }}
                </p>
            </div>
            <p v-if="failure" class="help" role="status">{{ failure }}</p>
            <div class="dlg-foot">
                <span>↑↓ to move</span><span>⏎ to open</span><span>Esc to close</span>
            </div>
        </div>
    </dialog>
</template>

<style scoped>
.watch-opt {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto;
    align-items: center;
    gap: 10px;
}
.watch-opt .meta {
    margin: 0;
}
.state {
    font-size: 9.5px;
    letter-spacing: 0.09em;
    text-transform: uppercase;
    font-weight: 700;
    padding: 2px 7px;
    border-radius: var(--radius-stamp);
    background: var(--brand-soft);
    color: var(--brand);
    white-space: nowrap;
}
.state.on {
    background: var(--paper-inset);
    color: var(--ink-tertiary);
}
</style>
