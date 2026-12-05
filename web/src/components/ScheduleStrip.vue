<script setup lang="ts">
/**
 * The schedule strip: one card per prompt that decides or reads something, each carrying its own
 * last run, next due time and the button that starts it.
 *
 * The cadence and the next due time are computed on the server from the same markers the scheduler
 * uses — the page never re-implements them, or the card would promise a rhythm the loop does not
 * keep.
 */
import { ref, type Component } from "vue";
import { ClipboardList, LineChart, Newspaper, RefreshCw, Wallet } from "lucide-vue-next";
import { api, type ScheduledPrompt } from "../api";
import { dayTime } from "../format";

const props = defineProps<{
    prompts: ScheduledPrompt[];
    now: string;
    running: number;
}>();
const emit = defineEmits<{ reload: [] }>();

const ICONS: Record<string, Component> = {
    plan_stock: ClipboardList,
    plan_fund: Wallet,
    plan_trade: LineChart,
    poll: RefreshCw,
    wire: Newspaper,
};

const due = (iso: string | null): string =>
    !iso ? "—" : Date.parse(iso) <= Date.parse(props.now) + 1000 ? "due now" : dayTime(iso);

const untilFinished = async (what: string): Promise<void> => {
    for (let i = 0; i < 40; i++) {
        await new Promise((r) => setTimeout(r, 1500));
        try {
            const s = await api.schedule();
            const p = s.prompts.find((x) => x.prompt === what);
            if (p?.last && p.last.status !== "running") {
                status.value = "";
                emit("reload");
                return;
            }
        } catch {
            return;
        }
    }
};

const runningWhat = ref("");
const status = ref("");

async function start(what: string): Promise<void> {
    if (runningWhat.value) return;
    runningWhat.value = what;
    status.value = "";
    try {
        await api.runNow(what);
        status.value = `${what.replace("_", " ")} started`;
        emit("reload");
        void untilFinished(what);
    } catch (e) {
        status.value = String(e);
    } finally {
        runningWhat.value = "";
    }
}
</script>

<template>
    <div class="runs">
        <article v-for="p in prompts" :key="p.prompt" class="run">
            <div class="body">
                <div class="top">
                    <component
                        :is="ICONS[p.prompt] ?? RefreshCw"
                        :size="15"
                        :stroke-width="1.75"
                        aria-hidden="true"
                    />
                    <h4>{{ p.label }}</h4>
                </div>
                <div class="meta">
                    <span
                        >Last <b>{{ p.last ? dayTime(p.last.at) : "never" }}</b></span
                    >
                    <span
                        >Next <b :title="p.rule">{{ due(p.next_due_at) }}</b></span
                    >
                </div>
                <p v-if="p.last?.error" class="err" :title="p.last.error">{{ p.last.error }}</p>
            </div>
            <button
                v-if="p.last?.status !== 'running'"
                class="mini"
                type="button"
                :disabled="!!runningWhat"
                @click="start(p.prompt)"
            >
                {{ runningWhat === p.prompt ? "Starting…" : "Run again" }}
            </button>
            <button v-else class="mini" type="button" disabled>Working…</button>
        </article>
        <p class="note" role="status">{{ status }}</p>
    </div>
</template>

<style scoped>
.runs {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 10px;
    margin-bottom: 14px;
}
.run {
    display: flex;
    align-items: center;
    gap: 10px;
    background: var(--paper-raised);
    border: 1px solid var(--rule-subtle);
    border-radius: var(--radius-card);
    padding: 11px 12px;
    box-shadow: var(--shadow-card);
    min-width: 0;
}
.body {
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex: 1;
    min-width: 0;
}
.top {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
}
.top svg {
    flex: none;
    color: var(--ink-tertiary);
}
h4 {
    margin: 0;
    flex: 1;
    min-width: 0;
    font-size: 13px;
    font-weight: 650;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
}
.meta {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 8px;
    font-family: var(--font-ledger);
    font-size: 11px;
    color: var(--ink-tertiary);
    font-variant-numeric: tabular-nums;
}
.meta span + span::before {
    content: "· ";
    color: var(--ink-muted);
}
.meta b {
    font-weight: 500;
    color: var(--ink-secondary);
}
.err {
    margin: 0;
    max-width: 100%;
    font-size: 11px;
    color: var(--stamp-oxide);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}
.mini {
    flex: none;
    font: inherit;
    font-size: 11px;
    line-height: 1;
    height: 26px;
    padding: 0 10px;
    border: 1px solid var(--rule);
    border-radius: var(--radius-pill);
    background: transparent;
    color: var(--ink-secondary);
    cursor: pointer;
}
.mini:hover:not(:disabled) {
    color: var(--ink);
    border-color: var(--rule-strong);
}
.mini:disabled {
    opacity: 0.5;
    cursor: default;
}
.note {
    grid-column: 1 / -1;
    margin: 0;
    font-size: 11px;
    color: var(--ink-tertiary);
}
.note:empty {
    display: none;
}
@media (max-width: 720px) {
    .runs {
        grid-template-columns: 1fr;
    }
}
</style>
