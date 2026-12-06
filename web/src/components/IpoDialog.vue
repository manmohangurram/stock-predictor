<script setup lang="ts">
/**
 * The one issue form: opened by a search result, by a row, and by nothing else. Adding an issue is
 * the act of applying, so the quantity and the price are the two fields the owner chooses; every
 * other fact is prefilled from NSE or typed because NSE does not publish it.
 */
import { computed, onMounted, reactive, ref } from "vue";
import { api, type IpoHit, type IpoInput, type IpoOutcome, type IpoRow } from "../api";
import { money } from "../format";
import AppDateField from "./ui/AppDateField.vue";

const props = defineProps<{ row: IpoRow | null; prefill: IpoHit | null }>();
const emit = defineEmits<{ close: []; saved: [] }>();

const dialog = ref<HTMLDialogElement | null>(null);
const busy = ref("");
const failure = ref("");
const lot = ref<number | null>(null);

const form = reactive({
    name: props.row?.name ?? props.prefill?.name ?? "",
    symbol: props.row?.symbol ?? props.prefill?.symbol ?? "",
    low: numberText(props.row?.price_low ?? props.prefill?.price_low),
    high: numberText(props.row?.price_high ?? props.prefill?.price_high),
    qty: numberText(props.row?.applied_qty),
    price: numberText(props.row?.applied_price ?? props.prefill?.price_high),
    opens: props.row?.opens_at ?? props.prefill?.opens_at ?? "",
    closes: props.row?.closes_at ?? props.prefill?.closes_at ?? "",
    allots: props.row?.allots_at ?? "",
    lists: props.row?.lists_at ?? "",
});

const editing = computed(() => props.row !== null);
const closed = computed(() => {
    if (!props.row) return false;
    if (props.row.status !== "applied") return false;
    if (!props.row.closes_at) return false;
    return props.row.closes_at < today();
});
const costs = computed(() => money((Number(form.qty) || 0) * (Number(form.price) || 0)));
const step = computed(() => lot.value ?? (Number(form.qty) || 1));

function numberText(v: number | null | undefined): string {
    if (v === null || v === undefined) return "";
    return String(v);
}

function today(): string {
    const d = new Date();
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function stepBy(sign: 1 | -1): void {
    const current = Number(form.qty) || 0;
    const next = current + sign * step.value;
    form.qty = String(next > 0 ? next : step.value);
}

async function loadLot(): Promise<void> {
    const symbol = form.symbol.trim();
    if (editing.value || !symbol) return;
    try {
        const detail = await api.ipoSheet(symbol);
        lot.value = detail.lot;
        if (!form.qty && detail.lot) form.qty = String(detail.lot);
        if (!form.name && detail.name) form.name = detail.name;
    } catch {
        // A missing sheet costs the default quantity, not the form.
    }
}

function payload(): IpoInput {
    return {
        name: form.name.trim(),
        symbol: form.symbol.trim(),
        price_low: numberOrNull(form.low),
        price_high: numberOrNull(form.high),
        lot: lot.value,
        applied_qty: Number(form.qty) || 0,
        applied_price: numberOrNull(form.price),
        opens_at: form.opens,
        closes_at: form.closes,
        allots_at: form.allots,
        lists_at: form.lists,
    };
}

function numberOrNull(raw: string): number | null {
    const n = Number(raw);
    return Number.isFinite(n) && n > 0 ? n : null;
}

async function save(): Promise<void> {
    if (busy.value) return;
    busy.value = "saving";
    failure.value = "";
    try {
        if (editing.value && props.row) {
            await api.patchIpo(props.row.name, payload());
        } else {
            await api.addIpo(payload());
        }
        emit("saved");
        close();
    } catch (e) {
        failure.value = String(e);
    } finally {
        busy.value = "";
    }
}

async function mark(outcome: IpoOutcome): Promise<void> {
    if (busy.value || !props.row) return;
    busy.value = outcome === "allotted" ? "marking the allotment" : "marking the rejection";
    failure.value = "";
    try {
        await api.patchIpo(props.row.name, { outcome });
        emit("saved");
        close();
    } catch (e) {
        failure.value = String(e);
    } finally {
        busy.value = "";
    }
}

async function remove(): Promise<void> {
    if (busy.value || !props.row) return;
    busy.value = "removing";
    failure.value = "";
    try {
        await api.removeIpo(props.row.name);
        emit("saved");
        close();
    } catch (e) {
        failure.value = String(e);
    } finally {
        busy.value = "";
    }
}

function close(): void {
    dialog.value?.close();
    emit("close");
}

onMounted(() => {
    dialog.value?.showModal();
    void loadLot();
});
</script>

<template>
    <dialog ref="dialog" class="add-dialog ipodlg" @close="emit('close')">
        <form class="ipodlg-form" @submit.prevent="save">
            <header class="ipodlg-head">
                <div>
                    <h2>{{ editing ? row?.name : "Add an issue" }}</h2>
                    <p>
                        {{
                            editing
                                ? "Mainboard · NSE · application in flight"
                                : "Adding it means you applied. Only applications are tracked."
                        }}
                    </p>
                </div>
            </header>

            <div class="ipodlg-body">
                <label class="fld">
                    <span>Name</span>
                    <input v-model="form.name" required autocomplete="off" />
                    <em v-if="!editing">type a name; the NSE list fills the rest</em>
                </label>
                <label class="fld">
                    <span>Symbol</span>
                    <input v-model="form.symbol" autocomplete="off" />
                </label>

                <label class="fld">
                    <span>Band low</span>
                    <input v-model="form.low" class="num" inputmode="decimal" />
                </label>
                <label class="fld">
                    <span>Band high</span>
                    <input v-model="form.high" class="num" inputmode="decimal" />
                </label>

                <AppDateField v-model="form.opens" label="Opens" name="opens" :note="''" />
                <AppDateField v-model="form.closes" label="Closes" name="closes" :note="''" />

                <AppDateField
                    v-model="form.allots"
                    label="Allotment"
                    name="allots"
                    note="NSE does not publish this"
                />
                <AppDateField
                    v-model="form.lists"
                    label="Lists"
                    name="lists"
                    note="required — the day the money moves"
                />

                <div class="ipodlg-bid">
                    <label class="fld">
                        <span>Applied qty</span>
                        <div class="qty-pick">
                            <button type="button" aria-label="One lot fewer" @click="stepBy(-1)">
                                −
                            </button>
                            <input v-model="form.qty" class="num" inputmode="numeric" />
                            <button type="button" aria-label="One lot more" @click="stepBy(1)">
                                +
                            </button>
                        </div>
                        <em v-if="lot">one lot is {{ lot }}</em>
                    </label>
                    <label class="fld">
                        <span>Applied price</span>
                        <input v-model="form.price" class="num" inputmode="decimal" />
                        <em>the cap you bid</em>
                    </label>
                    <div class="fld cost">
                        <span>Costs</span>
                        <b class="num">₹{{ costs }}</b>
                        <em>from the short-term book at allotment</em>
                    </div>
                </div>

                <div v-if="closed" class="ipodlg-outcome">
                    <span class="lbl">Outcome</span>
                    <div class="dseg" role="group" aria-label="Outcome">
                        <button type="button" :disabled="Boolean(busy)" @click="mark('allotted')">
                            Allotted
                        </button>
                        <button
                            type="button"
                            :disabled="Boolean(busy)"
                            @click="mark('not_allotted')"
                        >
                            Not allotted
                        </button>
                    </div>
                    <span class="hint">
                        Allotted posts a fill at ₹{{ money(Number(form.price) || 0) }}; Not allotted
                        is reviewed on the listing date.
                    </span>
                </div>
                <div v-else class="ipodlg-outcome">
                    <span class="lbl">Outcome</span>
                    <span class="hint">
                        Set after the close: Allotted posts a fill; Not allotted is reviewed on the
                        listing date.
                    </span>
                </div>

                <p v-if="failure" class="ipodlg-failure" role="alert">{{ failure }}</p>
            </div>

            <footer class="ipodlg-foot">
                <span class="note">
                    {{
                        busy ||
                        (editing
                            ? "Editable until the close; after it, only the outcome."
                            : "Nothing is saved until you add it.")
                    }}
                </span>
                <div class="btns">
                    <button
                        v-if="editing"
                        class="d-btn d-btn-sm quiet"
                        type="button"
                        :disabled="Boolean(busy)"
                        @click="remove"
                    >
                        Remove
                    </button>
                    <button class="d-btn d-btn-sm" type="button" @click="close">Cancel</button>
                    <button
                        class="d-btn d-btn-sm d-btn-primary"
                        type="submit"
                        :disabled="Boolean(busy)"
                    >
                        {{ editing ? "Save" : "Add the issue" }}
                    </button>
                </div>
            </footer>
        </form>
    </dialog>
</template>

<style scoped>
.ipodlg {
    width: 720px;
    max-width: calc(100vw - 32px);
    max-height: calc(100dvh - 96px);
    padding: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
}
.ipodlg-form {
    display: contents;
}
.ipodlg-head {
    flex: none;
    padding: 16px 20px 14px;
    border-bottom: 1px solid var(--rule-subtle);
}
.ipodlg-head h2 {
    margin: 0;
    font-size: 16px;
    font-weight: 650;
    letter-spacing: -0.01em;
}
.ipodlg-head p {
    margin: 3px 0 0;
    font-size: 11.5px;
    color: var(--ink-tertiary);
}
.ipodlg-body {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    padding: 16px 20px;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 14px 16px;
}
.ipodlg-body .fld {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
}
.ipodlg-body .fld em {
    font-style: normal;
    font-size: 10px;
    color: var(--ink-tertiary);
}
.ipodlg-body .fld input {
    width: 100%;
}
.ipodlg-bid {
    grid-column: 1 / -1;
    display: grid;
    grid-template-columns: 1fr 1fr 1fr;
    gap: 14px 16px;
}
.qty-pick {
    display: flex;
    align-items: center;
    gap: 6px;
}
.qty-pick input {
    flex: 1;
    min-width: 0;
    text-align: right;
}
.qty-pick button {
    flex: none;
    width: 32px;
    height: 34px;
    display: grid;
    place-items: center;
    padding: 0;
    border: 1px solid var(--rule-strong);
    border-radius: var(--radius-pill);
    background: var(--paper-raised);
    color: var(--ink-secondary);
    font: inherit;
    font-size: 16px;
    line-height: 1;
    cursor: pointer;
}
.qty-pick button:hover {
    border-color: var(--brand);
    color: var(--brand);
}
.cost b {
    display: flex;
    align-items: center;
    min-height: 34px;
    font-family: var(--font-ledger);
    font-size: 16px;
    font-weight: 500;
}
.ipodlg-outcome {
    grid-column: 1 / -1;
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    padding-top: 12px;
    border-top: 1px dashed var(--rule-subtle);
}
.ipodlg-outcome .lbl {
    font-size: 9px;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--ink-tertiary);
}
.ipodlg-outcome .hint {
    font-size: 11px;
    color: var(--ink-tertiary);
}
.ipodlg-failure {
    grid-column: 1 / -1;
    margin: 0;
    font-size: 11.5px;
    color: var(--stamp-oxide);
}
.ipodlg-foot {
    flex: none;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    padding: 12px 20px;
    border-top: 1px solid var(--rule-subtle);
    background: var(--paper-soft);
}
.ipodlg-foot .note {
    font-size: 11px;
    color: var(--ink-tertiary);
}
.ipodlg-foot .btns {
    display: flex;
    gap: 8px;
}
.quiet {
    color: var(--stamp-oxide);
}
@media (max-width: 560px) {
    .ipodlg {
        max-height: calc(100dvh - 32px);
        margin-top: 16px;
    }
    .ipodlg-head {
        padding: 14px 16px 12px;
    }
    .ipodlg-body {
        padding: 14px 16px;
        gap: 12px 10px;
    }
    .ipodlg-bid {
        grid-template-columns: 1fr 1fr;
        gap: 12px 10px;
    }
    .ipodlg-bid .cost {
        grid-column: 1 / -1;
    }
    .ipodlg-foot {
        flex-direction: column;
        align-items: stretch;
        padding: 12px 16px;
    }
    .ipodlg-foot .note {
        text-align: center;
    }
    .ipodlg-foot .btns {
        justify-content: flex-end;
    }
}
</style>
