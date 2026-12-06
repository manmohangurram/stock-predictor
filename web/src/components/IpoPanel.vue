<script setup lang="ts">
/**
 * The issues the owner applied for. The row is the application; the listing date carries its state,
 * and one click opens the form that edits it or records what the registrar answered.
 */
import { computed, onMounted, ref, watch } from "vue";
import { api, type IpoHit, type IpoRow } from "../api";
import { day, money } from "../format";
import IpoDialog from "./IpoDialog.vue";

const props = defineProps<{ add?: string | null; manual?: string | null }>();
const emit = defineEmits<{ changed: [] }>();

const rows = ref<IpoRow[]>([]);
const syncedAt = ref("");
const today = ref("");
const error = ref("");
const busy = ref(false);
const editing = ref<IpoRow | null>(null);
const adding = ref<IpoHit | null>(null);

const open = computed(() => editing.value !== null || adding.value !== null);

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function parts(iso: string | null): [number, number, number] | null {
    if (!iso) return null;
    const [y, m, d] = iso.split("-").map(Number);
    if (!y || !m || !d) return null;
    return [y, m, d];
}

function band(row: IpoRow): string {
    if (row.price_low === null && row.price_high === null) return "—";
    const low = row.price_low ?? row.price_high ?? 0;
    const high = row.price_high ?? low;
    return low === high ? `₹${money(low)}` : `₹${money(low)} – ₹${money(high)}`;
}

function bidding(row: IpoRow): string {
    const a = parts(row.opens_at);
    const b = parts(row.closes_at);
    if (!a && !b) return "—";
    if (!a) return day(row.closes_at);
    if (!b) return day(row.opens_at);
    const pad = (n: number) => String(n).padStart(2, "0");
    if (a[1] === b[1]) return `${pad(a[2])} – ${pad(b[2])} ${MONTHS[a[1] - 1]}`;
    return `${pad(a[2])} ${MONTHS[a[1] - 1]} – ${pad(b[2])} ${MONTHS[b[1] - 1]}`;
}

function subscription(row: IpoRow): string {
    if (row.subscription === null) return "";
    return `${row.subscription.toFixed(1)}×`;
}

function chip(row: IpoRow): { label: string; tone: string } | null {
    if (row.status === "allotted") return { label: "Allotted", tone: "ok" };
    if (row.status === "not_allotted") return { label: "Not allotted", tone: "graphite" };
    if (row.due) return { label: "Update status", tone: "due" };
    return null;
}

function countdown(row: IpoRow): string {
    if (chip(row) || !today.value) return "";
    const at = Date.parse(row.lists_at + "T00:00:00Z");
    const from = Date.parse(today.value + "T00:00:00Z");
    if (Number.isNaN(at) || Number.isNaN(from)) return "";
    const days = Math.round((at - from) / 86400000);
    if (days < 0) return "";
    if (days === 0) return "today";
    if (days === 1) return "tomorrow";
    return `in ${days} days`;
}

function whenSynced(): string {
    if (!syncedAt.value) return "";
    const at = new Date(syncedAt.value);
    if (Number.isNaN(at.valueOf())) return "";
    return at.toLocaleString("en-IN", {
        day: "2-digit",
        month: "short",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
    });
}

async function load(): Promise<void> {
    try {
        const page = await api.ipos();
        rows.value = page.rows;
        syncedAt.value = page.synced_at;
        today.value = page.today;
        error.value = "";
    } catch (e) {
        error.value = String(e);
    }
}

async function sync(): Promise<void> {
    if (busy.value) return;
    busy.value = true;
    error.value = "";
    try {
        await api.syncIpos();
        // The pull runs in the poll loop; give it a beat, then read what it wrote.
        await new Promise((r) => setTimeout(r, 3000));
        await load();
    } catch (e) {
        error.value = String(e);
    } finally {
        busy.value = false;
    }
}

function edit(row: IpoRow): void {
    editing.value = row;
}

function close(): void {
    editing.value = null;
    adding.value = null;
}

async function saved(): Promise<void> {
    await load();
    emit("changed");
}

// A search result lands here as its symbol; the cache holds the facts the form wants.
async function openFromSearch(symbol: string): Promise<void> {
    if (!symbol) return;
    try {
        const { hits } = await api.lookupIpo(symbol);
        const hit = hits.find((h) => h.symbol.toLowerCase() === symbol.toLowerCase()) ?? hits[0];
        if (hit) {
            adding.value = hit;
            return;
        }
    } catch {
        /* an empty cache still lets the symbol through */
    }
    adding.value = blankHit(symbol, "");
}

function blankHit(symbol: string, name: string): IpoHit {
    return {
        symbol,
        name,
        price_low: null,
        price_high: null,
        board: "",
        opens_at: null,
        closes_at: null,
        status: "",
        synced_at: "",
    };
}

watch(
    () => props.add,
    (symbol) => {
        if (symbol) void openFromSearch(symbol);
    },
    { immediate: true },
);

watch(
    () => props.manual,
    (name) => {
        if (name) adding.value = blankHit("", name);
    },
    { immediate: true },
);

onMounted(load);
defineExpose({ sync });
</script>

<template>
    <section class="panel">
        <div class="panel-head">
            <h2>Issues</h2>
            <div class="head-right">
                <span class="r">
                    {{ rows.length }} {{ rows.length === 1 ? "application" : "applications" }}
                    <span v-if="whenSynced()" class="desk-only">
                        · NSE list, {{ whenSynced() }}</span
                    >
                </span>
            </div>
        </div>

        <p v-if="error" class="err" role="alert">{{ error }}</p>

        <div v-if="rows.length" class="itab-wrap">
            <table class="itab">
                <colgroup>
                    <col />
                    <col style="width: 156px" />
                    <col class="c-bidding" style="width: 132px" />
                    <col style="width: 138px" />
                    <col style="width: 112px" />
                </colgroup>
                <thead>
                    <tr>
                        <th scope="col">Issue</th>
                        <th scope="col" class="num c-band">Band</th>
                        <th scope="col" class="num c-bidding">Bidding</th>
                        <th scope="col" class="num">Lists</th>
                        <th scope="col" class="num">Applied</th>
                    </tr>
                </thead>
                <tbody>
                    <tr
                        v-for="r in rows"
                        :key="r.id"
                        class="wrow"
                        tabindex="0"
                        role="button"
                        :aria-label="`${r.name}, open the issue`"
                        @click="edit(r)"
                        @keydown.enter="edit(r)"
                        @keydown.space.prevent="edit(r)"
                    >
                        <td class="nm">
                            <span class="nm-name">{{ r.name }}</span>
                            <span class="tk">{{ r.symbol ?? "—" }}</span>
                        </td>
                        <td class="num c-band">
                            {{ band(r) }}
                            <span v-if="subscription(r)" class="sub"
                                >{{ subscription(r) }} subscribed</span
                            >
                        </td>
                        <td class="num c-bidding">{{ bidding(r) }}</td>
                        <td class="num">
                            {{ day(r.lists_at) }}
                            <span v-if="chip(r)" class="sub">
                                <span class="pill" :class="chip(r)?.tone">{{
                                    chip(r)?.label
                                }}</span>
                            </span>
                            <span v-else-if="countdown(r)" class="sub">{{ countdown(r) }}</span>
                        </td>
                        <td class="num">
                            {{ r.applied_qty }}
                            <span v-if="r.applied_price" class="sub"
                                >at ₹{{ money(r.applied_price) }}</span
                            >
                        </td>
                    </tr>
                </tbody>
            </table>
        </div>

        <p v-else-if="!error" class="empty-note">
            No issue tracked. Search for one with ⌘K, and it lands here.
        </p>

        <IpoDialog v-if="open" :row="editing" :prefill="adding" @close="close" @saved="saved" />
    </section>
</template>

<style scoped>
.head-right {
    display: flex;
    align-items: center;
    gap: 12px;
}
.err {
    margin: 10px 16px;
    font-size: 11.5px;
    color: var(--stamp-oxide);
}
.itab-wrap {
    overflow-x: auto;
}
.itab {
    width: 100%;
    border-collapse: collapse;
    font-size: 12.5px;
    table-layout: fixed;
}
.itab th {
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
.itab td {
    padding: 10px 16px;
    border-top: 1px solid var(--rule-subtle);
    vertical-align: middle;
    overflow-wrap: anywhere;
}
.itab th.num,
.itab td.num {
    text-align: right;
    font-family: var(--font-ledger);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
}
.nm-name {
    font-weight: 600;
}
.tk {
    display: block;
    font-family: var(--font-ledger);
    font-size: 10px;
    color: var(--ink-tertiary);
    margin-top: 2px;
}
.sub {
    display: block;
    font-size: 10px;
    color: var(--ink-tertiary);
    margin-top: 2px;
}
.pill.due {
    background: var(--stamp-amber-bg);
    color: var(--stamp-amber);
}
.wrow {
    cursor: pointer;
}
.wrow:hover,
.wrow:focus-visible {
    background: var(--paper-soft);
}
.empty-note {
    margin: 0;
    padding: 18px 16px;
    font-size: 12px;
    color: var(--ink-tertiary);
}
@media (max-width: 760px) {
    .itab {
        table-layout: auto;
    }
    .itab col {
        width: auto !important;
    }
    .itab .c-band,
    .itab .c-bidding {
        display: none;
    }
    .itab th,
    .itab td {
        padding: 9px 12px;
    }
    .itab th:first-child,
    .itab td:first-child {
        padding-left: 14px;
    }
    .itab th:last-child,
    .itab td:last-child {
        padding-right: 14px;
    }
    .nm-name {
        white-space: normal;
    }
    .desk-only {
        display: none;
    }
}
</style>
