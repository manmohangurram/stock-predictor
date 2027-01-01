<script setup lang="ts">
/**
 * The app's only door. An icon in the top bar opens one dialog; a query answers from two places —
 * the market for instruments, the local copy of NSE's list for issues — and each result knows where
 * it leads: a stock is watched on the way, a fund is added, an issue goes to the form.
 */
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { Search } from "lucide-vue-next";
import { useRouter } from "vue-router";
import { api, type Hit, type IpoHit } from "../api";
import { prettyName } from "../format";
import { ensureSearchHit } from "../search-add";

type Option =
    | { kind: "instrument"; hit: Hit }
    | { kind: "issue"; hit: IpoHit }
    | { kind: "new"; name: string };

const router = useRouter();
const open = ref(false);
const query = ref("");
const instruments = ref<Hit[]>([]);
const issues = ref<IpoHit[]>([]);
const active = ref(0);
const searched = ref(false);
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
    const local = instruments.value.filter(indian);
    const issueOptions = issues.value.map<Option>((hit) => ({ kind: "issue", hit }));
    const typed = query.value.trim();
    if (searched.value && !issueOptions.length && !local.length && typed.length >= 2) {
        issueOptions.push({ kind: "new", name: typed });
    }
    return [
        {
            label: "Stocks",
            options: local
                .filter((h) => h.class !== "mutual_fund")
                .map<Option>((hit) => ({ kind: "instrument", hit })),
        },
        {
            label: "Mutual funds",
            options: local
                .filter((h) => h.class === "mutual_fund")
                .map<Option>((hit) => ({ kind: "instrument", hit })),
        },
        { label: "Issues", options: issueOptions },
    ].filter((g) => g.options.length);
});

const flat = computed(() => groups.value.flatMap((g) => g.options).slice(0, SHOWN));
const optionId = (o: Option): string => {
    const key = o.kind === "instrument" ? o.hit.code : o.kind === "issue" ? o.hit.symbol : "new";
    return `search-opt-${key.replace(/[^a-zA-Z0-9_-]/g, "-")}`;
};
const activeId = computed(() => {
    const o = flat.value[active.value];
    return o ? optionId(o) : undefined;
});
const selected = (o: Option): boolean => {
    const at = flat.value[active.value];
    if (!at) return false;
    if (at.kind === "instrument" && o.kind === "instrument") return at.hit.code === o.hit.code;
    if (at.kind === "issue" && o.kind === "issue") return at.hit.symbol === o.hit.symbol;
    if (at.kind === "new" && o.kind === "new") return at.name === o.name;
    return false;
};
const watchLabel = (h: Hit): string =>
    h.class !== "stock" ? "" : watched.value.has(h.code) ? "Watching" : "Watch";

async function show(): Promise<void> {
    open.value = true;
    query.value = "";
    instruments.value = [];
    issues.value = [];
    active.value = 0;
    failure.value = "";
    dialog.value?.showModal();
    requestAnimationFrame(() => input.value?.focus());
    try {
        watched.value = new Set(await api.watchSymbols());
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
        instruments.value = [];
        issues.value = [];
        searched.value = false;
        return;
    }
    const mine = ++seq;
    searched.value = false;
    const [found, local] = await Promise.all([
        api.search(q).catch(() => [] as Hit[]),
        api
            .lookupIpo(q)
            .then((r) => r.hits)
            .catch(() => [] as IpoHit[]),
    ]);
    if (mine !== seq) return;
    instruments.value = found;
    issues.value = local;
    active.value = 0;
    searched.value = true;
}

function onInput(): void {
    searched.value = false;
    window.clearTimeout(timer);
    timer = window.setTimeout(() => void search(), 220);
}

async function choose(option: Option | undefined): Promise<void> {
    if (!option || busy.value) return;
    busy.value = true;
    failure.value = "";
    try {
        if (option.kind === "new") {
            close();
            await router.push({ path: "/", query: { mode: "ipo", name: option.name } });
            return;
        }
        if (option.kind === "issue") {
            close();
            await router.push({ path: "/", query: { mode: "ipo", add: option.hit.symbol } });
            return;
        }
        const hit = option.hit;
        await ensureSearchHit(hit, watched.value);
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
        void choose(flat.value[active.value]);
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
    <button
        class="topsearch-btn icon-btn"
        type="button"
        aria-label="Search stocks, funds and issues"
        aria-haspopup="dialog"
        @click="show"
    >
        <Search :size="16" :stroke-width="1.75" aria-hidden="true" />
    </button>

    <dialog ref="dialog" class="add-dialog" aria-label="Search" @close="open = false">
        <div class="add-dialog-body">
            <div class="dlg-search">
                <input
                    ref="input"
                    type="search"
                    autocomplete="off"
                    aria-label="Search stocks, funds and issues"
                    placeholder="Infosys, INFY, or an IPO name…"
                    role="combobox"
                    :aria-expanded="flat.length > 0"
                    aria-controls="results"
                    :aria-activedescendant="activeId"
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
                            v-for="o in g.options"
                            :key="
                                o.kind === 'instrument'
                                    ? o.hit.code
                                    : o.kind === 'issue'
                                      ? o.hit.symbol
                                      : 'new'
                            "
                            :id="optionId(o)"
                            class="dlg-opt watch-opt"
                            :class="{ sel: selected(o) }"
                            role="option"
                            :aria-selected="selected(o)"
                            tabindex="-1"
                            @click="choose(o)"
                        >
                            <template v-if="o.kind === 'instrument'">
                                <b>{{ prettyName(o.hit.name) }}</b>
                                <span class="meta">{{ o.hit.code }}</span>
                                <span class="state" :class="{ on: watched.has(o.hit.code) }">{{
                                    watchLabel(o.hit)
                                }}</span>
                            </template>
                            <template v-else-if="o.kind === 'issue'">
                                <b>{{ prettyName(o.hit.name) }}</b>
                                <span class="meta">{{ o.hit.symbol }}</span>
                                <span class="state on">{{ o.hit.board || "issue" }}</span>
                            </template>
                            <template v-else>
                                <b>Add “{{ prettyName(o.name) }}” as an issue</b>
                                <span class="meta">not in NSE’s list</span>
                            </template>
                        </div>
                    </template>
                </template>
                <p v-else class="empty">
                    {{
                        query.trim().length < 2
                            ? "Type a name, a ticker, an AMFI code, or an issue."
                            : searched
                              ? "Nothing matches that."
                              : "Searching…"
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
.topsearch-btn {
    display: inline-grid;
}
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
