<script setup lang="ts">
/** When each plan may ask: stocks and funds in days, the trade book in dated ranges. */
import { computed, ref, watch } from "vue";
import { X } from "lucide-vue-next";

const props = defineProps<{ modelValue: string }>();
const emit = defineEmits<{ "update:modelValue": [string] }>();

interface Range {
    from: string;
    to: string;
    every_secs: number;
}
interface Purse {
    days: number;
    ranges: Range[];
}
interface Sched {
    stock: Purse;
    fund: Purse;
    trade: Purse;
}

const DEFAULT: Sched = {
    stock: { days: 1, ranges: [] },
    fund: { days: 1, ranges: [] },
    trade: {
        days: 0,
        ranges: [
            { from: "09:05:00", to: "10:00:00", every_secs: 900 },
            { from: "14:45:00", to: "15:15:00", every_secs: 900 },
        ],
    },
};

const copy = (s: Sched): Sched => JSON.parse(JSON.stringify(s)) as Sched;

function parse(raw: string): Sched {
    try {
        const s = JSON.parse(raw) as Partial<Sched>;
        const base = copy(DEFAULT);
        for (const key of ["stock", "fund", "trade"] as const) {
            const p = s[key];
            if (p) base[key] = { ...base[key], ...p, ranges: p.ranges ?? base[key].ranges };
        }
        return base;
    } catch {
        return copy(DEFAULT);
    }
}

const sched = ref<Sched>(parse(props.modelValue));

watch(
    () => props.modelValue,
    (raw) => {
        if (JSON.stringify(sched.value) !== raw) sched.value = parse(raw);
    },
);

watch(
    sched,
    (v) => {
        const raw = JSON.stringify(v);
        if (raw !== props.modelValue) emit("update:modelValue", raw);
    },
    { deep: true },
);

/** Seconds of the day, or null when the text is not a 24-hour clock. */
const clock = (t: string): number | null => {
    const m = /^(\d{1,2}):(\d{2})(?::(\d{2}))?$/.exec(t.trim());
    if (!m) return null;
    const h = Number(m[1]);
    const mi = Number(m[2]);
    const s = Number(m[3] ?? 0);
    return h > 23 || mi > 59 || s > 59 ? null : h * 3600 + mi * 60 + s;
};

const label = (sec: number): string =>
    `${String(Math.floor(sec / 3600)).padStart(2, "0")}:${String(Math.floor((sec % 3600) / 60)).padStart(2, "0")}`;

const every = (r: Range): number => Math.max(60, Math.min(14400, Number(r.every_secs) || 900));

const attempts = (p: Purse): number[] => {
    const set = new Set<number>();
    for (const r of p.ranges) {
        const from = clock(r.from);
        const to = clock(r.to);
        if (from === null || to === null || to <= from) continue;
        for (let s = from; s <= to && s <= 15 * 3600 + 20 * 60; s += every(r)) set.add(s);
    }
    return [...set].sort((a, b) => a - b);
};

const asks = (p: Purse): string => {
    const list = attempts(p);
    return list.length === 0 ? "nothing" : list.map(label).join(" · ");
};

/** The first thing wrong with this range's own fields, or empty. */
const rangeError = (r: Range): string => {
    const from = clock(r.from);
    const to = clock(r.to);
    if (from === null || to === null) return "Times are 24-hour — HH:MM or HH:MM:SS.";
    if (to <= from) return "The end has to be after the start.";
    const step = Number(r.every_secs);
    if (!(step >= 60 && step <= 14400) || step % 60 !== 0) return "Every 1 to 240 whole minutes.";
    return "";
};

/** One range may not run into another; said once, naming both. */
const overlap = computed(() => {
    const spans = sched.value.trade.ranges
        .map((r) => ({ from: clock(r.from), to: clock(r.to) }))
        .filter(
            (s): s is { from: number; to: number } =>
                s.from !== null && s.to !== null && s.to > s.from,
        )
        .sort((a, b) => a.from - b.from);
    for (let i = 1; i < spans.length; i++) {
        const previous = spans[i - 1];
        const current = spans[i];
        if (current.from < previous.to) {
            return `A range may not run into another: ${label(previous.from)}–${label(previous.to)} overlaps ${label(current.from)}–${label(current.to)}.`;
        }
    }
    return "";
});

const tradeOk = computed(
    () => sched.value.trade.ranges.every((r) => !rangeError(r)) && overlap.value === "",
);

const ranged = computed(() => sched.value.trade.ranges);

const remove = (i: number): void => {
    if (sched.value.trade.ranges.length <= 1) return;
    sched.value.trade.ranges = sched.value.trade.ranges.filter((_, n) => n !== i);
};

const add = (): void => {
    if (sched.value.trade.ranges.length >= 3) return;
    sched.value.trade.ranges = [...sched.value.trade.ranges, { from: "", to: "", every_secs: 900 }];
};

const setEvery = (r: Range, event: Event): void => {
    r.every_secs = Math.round(Number((event.target as HTMLInputElement).value) * 60);
};
</script>

<template>
    <div class="plan">
        <div v-for="key in ['stock', 'fund'] as const" :key="key" class="row">
            <div class="who">
                <b>{{ key === "stock" ? "Stocks" : "Mutual funds" }}</b>
                <span>{{ key === "stock" ? "Long-term book" : "Fund book — one NAV a day" }}</span>
            </div>
            <div class="ctrl">
                <label class="inline">
                    <span>Ask every</span>
                    <input
                        class="num short"
                        type="number"
                        min="1"
                        max="30"
                        v-model.number="sched[key].days"
                        :aria-label="`Days between ${key === 'stock' ? 'stock' : 'fund'} plans`"
                    />
                    <span>days</span>
                </label>
            </div>
            <p class="note" :class="{ err: !(sched[key].days >= 1 && sched[key].days <= 30) }">
                <template v-if="sched[key].days >= 1 && sched[key].days <= 30">
                    <span class="k">Next</span>
                    <b class="num">{{
                        sched[key].days === 1
                            ? "at the next open"
                            : `every ${sched[key].days} days, at the open`
                    }}</b>
                </template>
                <template v-else>Ask every 1 to 30 days.</template>
            </p>
        </div>

        <div class="row">
            <div class="who">
                <b>Short-term</b>
                <span>Trade book</span>
            </div>

            <div class="ctrl stacked">
                <div v-for="(r, i) in ranged" :key="i" class="range">
                    <input
                        class="time num"
                        type="text"
                        spellcheck="false"
                        v-model="r.from"
                        :aria-label="`Range ${i + 1} start`"
                    />
                    <span class="arrow" aria-hidden="true">→</span>
                    <input
                        class="time num"
                        type="text"
                        spellcheck="false"
                        v-model="r.to"
                        :aria-label="`Range ${i + 1} end`"
                    />
                    <span class="every">
                        every
                        <input
                            class="num short"
                            type="number"
                            min="1"
                            max="240"
                            :value="Math.round(Number(r.every_secs) / 60)"
                            :aria-label="`Minutes between attempts in range ${i + 1}`"
                            @input="setEvery(r, $event)"
                        />
                        min
                    </span>
                    <button
                        class="drop"
                        type="button"
                        :disabled="ranged.length <= 1"
                        :aria-label="`Remove range ${i + 1}`"
                        @click="remove(i)"
                    >
                        <X :size="11" :stroke-width="2.5" aria-hidden="true" />
                    </button>
                    <p v-if="rangeError(r)" class="note err tight" role="alert">
                        {{ rangeError(r) }}
                    </p>
                </div>
                <button class="add" type="button" :disabled="ranged.length >= 3" @click="add">
                    + Add a range
                </button>
                <p v-if="overlap" class="note err tight" role="alert">{{ overlap }}</p>
            </div>

            <p v-if="tradeOk" class="note">
                <span class="k">Asks at</span>
                <b class="num">{{ asks(sched.trade) }}</b>
            </p>
        </div>
    </div>
</template>

<style scoped>
.plan {
    margin-top: 4px;
}
.row {
    display: grid;
    grid-template-columns: 150px minmax(0, 1fr);
    gap: 6px 16px;
    align-items: start;
    padding: 10px 0;
    border-bottom: 1px solid var(--rule-subtle);
}
.row:last-child {
    border-bottom: 0;
}
.who {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding-top: 4px;
}
.who b {
    font-size: 12px;
    font-weight: 600;
}
.who span {
    font-size: 10px;
    color: var(--ink-tertiary);
}
.ctrl {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 14px;
    min-width: 0;
}
.ctrl.stacked {
    flex-direction: column;
    align-items: flex-start;
}
.range {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
}
.range .note {
    flex-basis: 100%;
}
.inline,
.every {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 11px;
    color: var(--ink-secondary);
}
.time {
    width: 88px;
    height: 26px;
    padding: 0 7px;
    border: 1px solid var(--rule);
    border-radius: var(--radius);
    background: var(--paper);
    color: var(--ink);
    font-size: 11px;
    text-align: center;
}
.short {
    width: 54px;
    height: 26px;
    padding: 0 6px;
    border: 1px solid var(--rule);
    border-radius: var(--radius);
    background: var(--paper);
    color: var(--ink);
    font-size: 11px;
    text-align: center;
}
.time:focus-visible,
.short:focus-visible {
    outline: 2px solid var(--rule-focus);
    outline-offset: 1px;
}
.arrow {
    color: var(--ink-tertiary);
    font-size: 12px;
}
.drop {
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border: 0;
    border-radius: 50%;
    background: transparent;
    color: var(--ink-tertiary);
    cursor: pointer;
}
.drop:hover {
    background: var(--paper-inset);
    color: var(--ink);
}
.drop:disabled {
    opacity: 0.35;
    cursor: default;
}
.add {
    height: 24px;
    padding: 0 10px;
    border: 1px dashed var(--rule-strong);
    border-radius: var(--radius-pill);
    background: transparent;
    color: var(--ink-secondary);
    font: inherit;
    font-size: 10.5px;
    cursor: pointer;
}
.add:hover {
    color: var(--ink);
    border-color: var(--ink-tertiary);
}
.add:disabled {
    opacity: 0.4;
    cursor: default;
}
.note {
    grid-column: 2;
    margin: 2px 0 0;
    font-size: 10.5px;
    color: var(--ink-tertiary);
}
.note.tight {
    margin-top: 0;
}
.note b {
    color: var(--ink-secondary);
    font-weight: 500;
}
.note .k {
    margin-right: 6px;
    font-size: 9px;
    font-weight: 650;
    letter-spacing: 0.08em;
    text-transform: uppercase;
}
.note.err {
    color: var(--stamp-oxide);
}
@media (max-width: 900px) {
    .row {
        grid-template-columns: 1fr;
    }
    .who {
        flex-direction: row;
        align-items: baseline;
        gap: 6px;
        padding-top: 0;
    }
    .note {
        grid-column: 1;
    }
}
</style>
