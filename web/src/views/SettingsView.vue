<script setup lang="ts">
/**
 * Settings: six routed tabs, each stamped on its own.
 *
 * Every value is a database row the next tick reads, so the page never restarts the app. The tab is
 * a URL, a draft lives per tab, and a secret is only sent when one was typed — an empty box means
 * "keep the stored key".
 */
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, type Settings } from "../api";
import { humanDuration } from "../lib/duration";
import { money } from "../format";
import { pill } from "../components/stamp";
import SettingField from "../components/SettingField.vue";
import PlanSchedule from "../components/PlanSchedule.vue";
import SettingsRail from "../components/SettingsRail.vue";
import { patchFor, seed, type Tab } from "../settings-patch";

const route = useRoute();
const router = useRouter();
const data = ref<Settings | null>(null);
const values = reactive<Record<string, string>>({});
const saved = ref<Record<string, string>>({});
const status = ref("");
const error = ref("");
const notifyStatus = ref("");
const proxyStatus = ref("");
const busy = ref(false);

const PAUSES = [
    { id: "stock", from: "pause_stock_from", to: "pause_stock_to", label: "Long-term stocks" },
    { id: "mf", from: "pause_mf_from", to: "pause_mf_to", label: "Mutual funds" },
    { id: "trade", from: "pause_trade_from", to: "pause_trade_to", label: "Short-term" },
] as const;

const PRESETS = [
    { id: "week", label: "1 week" },
    { id: "month", label: "1 month" },
    { id: "two", label: "2 months" },
    { id: "custom", label: "Custom" },
] as const;

type Preset = (typeof PRESETS)[number]["id"] | null;

const isoDay = (d: Date): string =>
    `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

const todayISO = (): string => isoDay(new Date());

const addDays = (day: string, n: number): string => {
    const d = new Date(`${day}T00:00:00`);
    d.setDate(d.getDate() + n);
    return isoDay(d);
};

const addMonths = (day: string, n: number): string => {
    const d = new Date(`${day}T00:00:00`);
    d.setMonth(d.getMonth() + n);
    return isoDay(d);
};

/** The span the stored dates describe; a pair that matches no preset is Custom. */
function presetOf(from: string, to: string): Preset {
    if (!from || !to) return null;
    if (to === addDays(from, 7)) return "week";
    if (to === addMonths(from, 1)) return "month";
    if (to === addMonths(from, 2)) return "two";
    return "custom";
}

const purseOn = (p: (typeof PAUSES)[number]): boolean => Boolean(values[p.from] && values[p.to]);

/** The date inputs stay open after Custom is chosen, even while the dates still match a span. */
const customOpen = ref<Record<string, boolean>>({});

const showDates = (p: (typeof PAUSES)[number]): boolean =>
    presetOf(values[p.from] ?? "", values[p.to] ?? "") === "custom" ||
    customOpen.value[p.id] === true;

function chipOn(p: (typeof PAUSES)[number], id: (typeof PRESETS)[number]["id"]): boolean {
    if (id === "custom") return showDates(p);
    return !customOpen.value[p.id] && presetOf(values[p.from] ?? "", values[p.to] ?? "") === id;
}

function togglePurse(p: (typeof PAUSES)[number], on: boolean): void {
    customOpen.value[p.id] = false;
    if (!on) {
        values[p.from] = "";
        values[p.to] = "";
        return;
    }
    const start = todayISO();
    values[p.from] = start;
    values[p.to] = addDays(start, 7);
}

function choosePreset(p: (typeof PAUSES)[number], preset: (typeof PRESETS)[number]["id"]): void {
    if (preset === "custom") {
        customOpen.value[p.id] = true;
        if (!values[p.from] || !values[p.to]) {
            const start = todayISO();
            values[p.from] = start;
            values[p.to] = addDays(start, 7);
        }
        return;
    }
    customOpen.value[p.id] = false;
    const start = values[p.from] || todayISO();
    values[p.from] = start;
    values[p.to] =
        preset === "week"
            ? addDays(start, 7)
            : preset === "month"
              ? addMonths(start, 1)
              : addMonths(start, 2);
}

const TABS: { id: Tab; title: string; card: string; lede: string }[] = [
    {
        id: "money",
        title: "Money",
        card: "Allowances",
        lede: "Three purses, each granted monthly and each expiring: long-term stocks, mutual funds, and the short-term book. They never share money.",
    },
    {
        id: "risk",
        title: "Risk limits",
        card: "Limits",
        lede: "What a suggestion may be, per purse. The validator refuses a proposal outside these numbers rather than shrinking it.",
    },
    {
        id: "model",
        title: "Model",
        card: "Provider",
        lede: "Which chat API writes the paragraph. Without a key the rules run alone and no call is made.",
    },
    {
        id: "notifications",
        title: "Notifications",
        card: "Push services",
        lede: "Where a decided trade reaches your phone. Turn on ntfy, PushGo, or both; nothing is pushed while every service is off.",
    },
    {
        id: "cadence",
        title: "Cadence",
        card: "Polling",
        lede: "How often the app wakes, and when it is allowed to spend a model call. Changes apply on the next tick — no restart.",
    },
    {
        id: "network",
        title: "Network",
        card: "Proxy",
        lede: "The proxy every outbound request goes through. Paste the complete URL; a password in it is encrypted at rest like a key.",
    },
];

const tab = computed<Tab>(() => {
    const want = String(route.params.tab ?? "money");
    return (TABS.some((t) => t.id === want) ? want : "money") as Tab;
});
const spec = computed(() => TABS.find((t) => t.id === tab.value)!);
const dirty = computed(() => JSON.stringify(values) !== JSON.stringify(saved.value));

const drafts: Partial<Record<Tab, Record<string, string>>> = {};

function stashDraft(which: Tab): void {
    if (dirty.value) drafts[which] = { ...values };
    else delete drafts[which];
}

function seedTab(): void {
    if (!data.value) return;
    const seeded = seed(tab.value, data.value);
    for (const k of Object.keys(values)) delete values[k];
    Object.assign(values, drafts[tab.value] ?? seeded);
    saved.value = { ...seeded };
    customOpen.value = {};
    status.value = "";
}

function resetTab(): void {
    delete drafts[tab.value];
    seedTab();
}

async function load(): Promise<void> {
    try {
        data.value = await api.settings();
        error.value = "";
        seedTab();
    } catch (e) {
        error.value = String(e);
    }
}

async function save(): Promise<void> {
    const result = patchFor(tab.value, values);
    if ("error" in result) {
        status.value = result.error;
        return;
    }
    busy.value = true;
    status.value = "Saving…";
    try {
        const res = await api.putSettings(result.patch);
        if (!res.ok) {
            status.value = String(res.body.error ?? "rejected");
            if (tab.value === "money" && res.body.error === "below_committed") {
                status.value = `Committed is ${res.body.committed} — the budget cannot go below it.`;
            }
            return;
        }
        delete drafts[tab.value];
        await load();
        status.value = "Saved.";
    } catch (e) {
        status.value = String(e);
    } finally {
        busy.value = false;
    }
}

async function testNotify(): Promise<void> {
    notifyStatus.value = "Sending…";
    try {
        const res = await api.testNotify();
        notifyStatus.value = res.ok
            ? "Sent to every enabled service. Check your phone."
            : `Failed: ${res.body.error ?? "unknown error"}`;
    } catch (e) {
        notifyStatus.value = String(e);
    }
}

const isOn = (key: string): boolean => values[key] === "1";
function toggleSwitch(key: string, on: boolean): void {
    values[key] = on ? "1" : "0";
}

async function clearProxy(): Promise<void> {
    if (busy.value) return;
    busy.value = true;
    proxyStatus.value = "Clearing…";
    try {
        const res = await api.putSettings({ proxy: "" });
        if (!res.ok) {
            proxyStatus.value = String(res.body.error ?? "rejected");
            return;
        }
        delete drafts[tab.value];
        await load();
        proxyStatus.value = "Proxy removed — requests go direct.";
    } catch (e) {
        proxyStatus.value = String(e);
    } finally {
        busy.value = false;
    }
}

async function testProxy(): Promise<void> {
    proxyStatus.value = "Sending one request through it…";
    try {
        const r = await api.testProxy();
        proxyStatus.value = r.ok
            ? `Proxy works · target answered HTTP ${r.status} · ${r.millis} ms`
            : `Failed after ${r.millis} ms — ${r.error}`;
    } catch (e) {
        proxyStatus.value = String(e);
    }
}

const tabLabel = (t: (typeof TABS)[number]): string => {
    const s = data.value;
    if (!s) return t.title;
    if (t.id === "model") return s.llm_key_configured ? t.title : `${t.title} · no key`;
    if (t.id === "notifications")
        return s.ntfy_enabled || s.pushgo_enabled ? t.title : `${t.title} · off`;
    if (t.id === "network") return s.runtime.proxy_configured ? t.title : `${t.title} · direct`;
    return t.title;
};

onMounted(load);
watch(tab, (_next, prev) => {
    if (prev) stashDraft(prev);
    seedTab();
});
watch(
    () => route.params.tab,
    (want) => {
        if (!want) void router.replace(`/settings/${tab.value}`);
    },
);

const LIMITS = [
    ["min_profit_pct", "Minimum profit", "0.5", "%"],
    ["max_profit_pct", "Maximum profit", "0.5", "%"],
    ["min_trade_amount", "Smallest trade", "1", ""],
    ["max_trade_amount", "Largest trade", "1", ""],
    ["max_instrument_pct", "One stock may be", "1", "%"],
] as const;

const every = (key: "poll_secs" | "off_hours_secs"): string =>
    `wakes every ${humanDuration(Number(values[key] ?? 0))}`;
</script>

<template>
    <div v-if="error" class="error-band">Something failed: {{ error }}</div>
    <template v-else-if="data">
        <div class="settings-page">
            <div class="settings-head">
                <header class="pg-top">
                    <div class="pg-main">
                        <h1 class="pg-title">Settings</h1>
                        <div class="pg-sub">
                            Every value is a database row, applied on the next tick
                        </div>
                    </div>
                    <div class="pg-side">
                        <div class="saveacts">
                            <span
                                v-html="pill(dirty ? 'todo' : 'ok', dirty ? 'unsaved' : 'saved')"
                            />
                            <span class="hint grow" role="status">{{ status }}</span>
                            <button
                                class="d-btn d-btn-sm d-btn-ghost"
                                type="button"
                                @click="resetTab"
                            >
                                Discard
                            </button>
                            <button
                                class="d-btn d-btn-sm d-btn-primary"
                                type="submit"
                                form="settings-form"
                                :disabled="busy"
                            >
                                Save
                            </button>
                        </div>
                    </div>
                </header>
            </div>

            <div class="settings">
                <SettingsRail :current="tab" />

                <main class="settings-pane" role="tabpanel" :id="`panel-${tab}`">
                    <form id="settings-form" autocomplete="off" @submit.prevent="save">
                        <div class="formcard">
                            <h3>{{ spec.card }}</h3>
                            <p class="lead">{{ spec.lede }}</p>
                            <div class="formgrid">
                                <template v-if="tab === 'money'">
                                    <SettingField
                                        id="budget"
                                        label="Monthly allowance · long-term stocks"
                                        :unit="data.currency"
                                        type="number"
                                        step="1"
                                        v-model="values.budget"
                                        :help="`Bought and held for six months or more. ${money(data.available, 0)} free this month. Unspent expires.`"
                                    />
                                    <SettingField
                                        id="mf_budget"
                                        label="Monthly allowance · mutual funds"
                                        :unit="data.currency"
                                        type="number"
                                        step="1"
                                        v-model="values.mf_budget"
                                        :help="`A fund is a six-month-plus commitment: a buy settles in about a day, but selling returns the cash only after about four days. ${money(data.mf_available, 0)} free this month.`"
                                    />
                                    <SettingField
                                        id="trading_budget"
                                        label="Monthly allowance · short-term"
                                        :unit="data.currency"
                                        type="number"
                                        step="1"
                                        v-model="values.trading_budget"
                                        :help="`One hour to one week, stocks only. ${money(data.trading_available, 0)} free this month.`"
                                    />
                                    <div class="field">
                                        <label class="lbl" for="currency">Currency</label>
                                        <select
                                            id="currency"
                                            v-model="values.currency"
                                            name="currency"
                                            :disabled="data.currency_locked"
                                        >
                                            <option
                                                v-for="c in ['INR', 'USD', 'EUR', 'GBP']"
                                                :key="c"
                                                :value="c"
                                            >
                                                {{ c }}
                                            </option>
                                        </select>
                                        <p class="help">
                                            {{
                                                data.currency_locked
                                                    ? "Currency is fixed once the ledger has entries."
                                                    : "Locked permanently after the first recorded transaction."
                                            }}
                                        </p>
                                    </div>
                                </template>

                                <template v-else-if="tab === 'risk'">
                                    <table class="limits-table wide">
                                        <thead>
                                            <tr>
                                                <th scope="col">Limit</th>
                                                <th scope="col">Long-term limits</th>
                                                <th scope="col">Short-term limits</th>
                                            </tr>
                                        </thead>
                                        <tbody>
                                            <tr
                                                v-for="[key, label, step, unit] in LIMITS"
                                                :key="key"
                                            >
                                                <th scope="row">{{ label }} {{ unit }}</th>
                                                <td v-for="mode in ['long', 'trade']" :key="mode">
                                                    <input
                                                        :id="`${mode}_${key}`"
                                                        :name="`${mode}_${key}`"
                                                        type="number"
                                                        min="0"
                                                        :step="step"
                                                        v-model="values[`${mode}_${key}`]"
                                                        :aria-label="`${label}, ${mode === 'long' ? 'long-term' : 'trading'}`"
                                                    />
                                                </td>
                                            </tr>
                                        </tbody>
                                    </table>
                                    <p class="help wide">
                                        A take-profit below this is rejected, and so is a target
                                        above the maximum: no fantasy numbers. Percentages are of
                                        that pot, so the caps keep their meaning when the budget
                                        changes; a stock's own profit expectation must fall inside
                                        the band, and the band's maximum always wins. Amounts are in
                                        {{ data.currency }}.
                                    </p>
                                    <p class="help wide">
                                        A smallest trade below this is not worth its fees; a largest
                                        trade caps one fill. One stock may be at most its share of
                                        the pot.
                                    </p>
                                </template>

                                <template v-else-if="tab === 'model'">
                                    <div class="field">
                                        <label class="lbl" for="llm_provider">Provider</label>
                                        <select
                                            id="llm_provider"
                                            v-model="values.llm_provider"
                                            name="llm_provider"
                                        >
                                            <option value="deepseek">DeepSeek</option>
                                            <option value="openai">OpenAI</option>
                                            <option value="gemini">Google Gemini</option>
                                            <option value="custom">
                                                OpenAI-compatible (OpenRouter, Groq, Ollama…)
                                            </option>
                                        </select>
                                    </div>
                                    <SettingField
                                        id="llm_model"
                                        label="Model"
                                        v-model="values.llm_model"
                                        placeholder="default for the provider"
                                        help="Leave blank to use the provider's default."
                                    />
                                    <SettingField
                                        id="llm_base_url"
                                        label="Base URL"
                                        v-model="values.llm_base_url"
                                        placeholder="default for the provider"
                                        help="Change it for a proxy or a local Ollama: <code>http://localhost:11434/v1</code>."
                                    />
                                    <SettingField
                                        id="llm_key"
                                        label="API key"
                                        type="password"
                                        v-model="values.llm_key"
                                        :placeholder="
                                            data.llm_key_configured
                                                ? '•••••••• configured — leave blank to keep'
                                                : 'key for the selected provider'
                                        "
                                        :help="
                                            data.llm_key_configured
                                                ? 'Configured. The key is never shown again, here or over the API.'
                                                : 'Without a key the rules run alone and no model call is made.'
                                        "
                                    />
                                </template>

                                <template v-else-if="tab === 'notifications'">
                                    <div class="field wide notif-service">
                                        <div class="notif-head">
                                            <div>
                                                <span class="notif-name">ntfy</span>
                                                <span class="notif-note"
                                                    >A topic on ntfy.sh or your own server</span
                                                >
                                            </div>
                                            <label class="switch">
                                                <input
                                                    type="checkbox"
                                                    :checked="isOn('ntfy_enabled')"
                                                    aria-label="Enable ntfy"
                                                    @change="
                                                        toggleSwitch(
                                                            'ntfy_enabled',
                                                            ($event.target as HTMLInputElement)
                                                                .checked,
                                                        )
                                                    "
                                                />
                                                <span class="switch-track">
                                                    <span class="switch-thumb"></span>
                                                </span>
                                                <span>{{
                                                    isOn("ntfy_enabled") ? "On" : "Off"
                                                }}</span>
                                            </label>
                                        </div>
                                        <div class="notif-fields">
                                            <SettingField
                                                id="ntfy_topic"
                                                label="Topic"
                                                v-model="values.ntfy_topic"
                                                placeholder="stock-predictor-7f3k9m2q"
                                                help="Subscribe to this topic in the ntfy app. Anyone who knows the name can read it."
                                            />
                                            <SettingField
                                                id="ntfy_url"
                                                label="Server"
                                                v-model="values.ntfy_url"
                                                placeholder="https://ntfy.sh"
                                                help="Use your own ntfy instance here if you self-host one."
                                            />
                                            <SettingField
                                                id="ntfy_token"
                                                label="Access token"
                                                type="password"
                                                v-model="values.ntfy_token"
                                                :placeholder="
                                                    data.ntfy_token_configured
                                                        ? '•••••••• configured — leave blank to keep'
                                                        : 'tk_… (only for a protected topic)'
                                                "
                                                :help="
                                                    data.ntfy_token_configured
                                                        ? 'Configured. The token is never shown again, here or over the API.'
                                                        : 'Optional. Needed only when the topic requires authentication.'
                                                "
                                            />
                                        </div>
                                    </div>

                                    <div class="field wide notif-service">
                                        <div class="notif-head">
                                            <div>
                                                <span class="notif-name">PushGo</span>
                                                <span class="notif-note"
                                                    >A channel on the PushGo gateway</span
                                                >
                                            </div>
                                            <label class="switch">
                                                <input
                                                    type="checkbox"
                                                    :checked="isOn('pushgo_enabled')"
                                                    aria-label="Enable PushGo"
                                                    @change="
                                                        toggleSwitch(
                                                            'pushgo_enabled',
                                                            ($event.target as HTMLInputElement)
                                                                .checked,
                                                        )
                                                    "
                                                />
                                                <span class="switch-track">
                                                    <span class="switch-thumb"></span>
                                                </span>
                                                <span>{{
                                                    isOn("pushgo_enabled") ? "On" : "Off"
                                                }}</span>
                                            </label>
                                        </div>
                                        <div class="notif-fields">
                                            <SettingField
                                                id="pushgo_channel"
                                                label="Channel ID"
                                                v-model="values.pushgo_channel"
                                                placeholder="channel id from the PushGo app"
                                                help="Create a channel in the PushGo client and paste its ID here."
                                            />
                                            <SettingField
                                                id="pushgo_password"
                                                label="Channel password"
                                                type="password"
                                                v-model="values.pushgo_password"
                                                :placeholder="
                                                    data.pushgo_password_configured
                                                        ? '•••••••• configured — leave blank to keep'
                                                        : '8–128 characters'
                                                "
                                                :help="
                                                    data.pushgo_password_configured
                                                        ? 'Configured. The password is never shown again, here or over the API.'
                                                        : 'The channel password created with the channel. Stored encrypted.'
                                                "
                                            />
                                            <SettingField
                                                id="pushgo_url"
                                                label="Gateway"
                                                v-model="values.pushgo_url"
                                                placeholder="https://gateway.pushgo.dev"
                                                help="The public gateway, or your own self-hosted one."
                                            />
                                            <SettingField
                                                id="pushgo_token"
                                                label="Gateway token"
                                                type="password"
                                                v-model="values.pushgo_token"
                                                :placeholder="
                                                    data.pushgo_token_configured
                                                        ? '•••••••• configured — leave blank to keep'
                                                        : 'optional'
                                                "
                                                :help="
                                                    data.pushgo_token_configured
                                                        ? 'Configured. The token is never shown again, here or over the API.'
                                                        : 'Only for a private gateway that sets PUSHGO_TOKEN.'
                                                "
                                            />
                                        </div>
                                    </div>

                                    <div class="row wide">
                                        <button
                                            class="d-btn d-btn-sm"
                                            type="button"
                                            @click="testNotify"
                                        >
                                            Send test
                                        </button>
                                        <span class="help" role="status">{{ notifyStatus }}</span>
                                    </div>
                                </template>

                                <template v-else-if="tab === 'cadence'">
                                    <SettingField
                                        id="poll_secs"
                                        label="Poll while the market is open"
                                        :unit="data.currency === 'INR' ? 'seconds' : 'seconds'"
                                        type="number"
                                        step="60"
                                        v-model="values.poll_secs"
                                        :help="`09:00–16:00 IST, Monday to Friday — ${every('poll_secs')}.`"
                                    />
                                    <SettingField
                                        id="off_hours_secs"
                                        label="Poll when the market is closed"
                                        unit="seconds"
                                        type="number"
                                        step="60"
                                        v-model="values.off_hours_secs"
                                        :help="`Outside that window, only to catch headlines — ${every('off_hours_secs')}.`"
                                    />
                                    <SettingField
                                        id="news_poll_mins"
                                        label="News wire poll"
                                        unit="minutes"
                                        type="number"
                                        step="1"
                                        min="1"
                                        max="240"
                                        v-model="values.news_poll_mins"
                                        help="How often the India-market feed is checked. Each watched name is queried once a day."
                                    />
                                    <SettingField
                                        id="prompt_window_hours"
                                        label="Tape in each prompt"
                                        unit="hours"
                                        type="number"
                                        step="1"
                                        min="1"
                                        max="24"
                                        v-model="values.prompt_window_hours"
                                        help="Hours of 15-minute bars the model sees — the biggest lever on token cost."
                                    />
                                    <SettingField
                                        id="daily_cap"
                                        label="Model calls per day, at most"
                                        unit="calls"
                                        type="number"
                                        step="1"
                                        v-model="values.daily_cap"
                                        help="Past it, the rules run alone for the rest of the day."
                                    />
                                    <SettingField
                                        id="min_price_move"
                                        label="Call only if the price moved"
                                        :unit="data.currency"
                                        type="number"
                                        step="0.5"
                                        v-model="values.min_price_move"
                                        help="Since the last call. A new headline always earns a call regardless."
                                    />
                                </template>

                                <template v-else-if="tab === 'network'">
                                    <SettingField
                                        id="proxy"
                                        label="Proxy URL"
                                        type="password"
                                        v-model="values.proxy"
                                        :placeholder="
                                            data.runtime.proxy_configured
                                                ? `•••••••• configured — leave blank to keep (${data.runtime.proxy_host})`
                                                : 'http://user:pass@10.0.0.2:3128'
                                        "
                                        help="The complete URL, credentials included: <code>http://user:pass@10.0.0.2:3128</code>. Stored encrypted like a password and never returned by the API. Leave blank to keep the stored one. The environment's <code>HTTP_PROXY</code> is never used."
                                    />
                                    <SettingField
                                        id="proxy_bypass"
                                        label="Bypass for"
                                        v-model="values.proxy_bypass"
                                        placeholder="localhost,127.0.0.1,…"
                                        help="Comma-separated hosts that skip the proxy. There is no <code>NO_PROXY</code> here, on purpose."
                                    />
                                    <div class="row wide">
                                        <button
                                            class="d-btn d-btn-sm"
                                            type="button"
                                            @click="testProxy"
                                        >
                                            Test
                                        </button>
                                        <button
                                            v-if="data.runtime.proxy_configured"
                                            class="d-btn d-btn-sm d-btn-ghost"
                                            type="button"
                                            :disabled="busy"
                                            @click="clearProxy"
                                        >
                                            Remove proxy
                                        </button>
                                        <span class="help" role="status">{{ proxyStatus }}</span>
                                    </div>
                                </template>
                            </div>
                        </div>
                        <div v-if="tab === 'money'" class="formcard">
                            <h3>Self-funded windows</h3>
                            <p class="lead">
                                A purse inside its window buys only with money its own sales free.
                                It lapses on its own date, and the plan still asks — it may just
                                sell.
                            </p>
                            <div class="formgrid">
                                <div class="field wide">
                                    <span class="lbl">Purses</span>
                                    <div class="pause-rows">
                                        <div v-for="p in PAUSES" :key="p.id" class="pause-row">
                                            <div class="pause-head">
                                                <span class="pause-name">{{ p.label }}</span>
                                                <label class="switch">
                                                    <input
                                                        type="checkbox"
                                                        :checked="purseOn(p)"
                                                        :aria-label="`${p.label}: self-funded`"
                                                        @change="
                                                            togglePurse(
                                                                p,
                                                                ($event.target as HTMLInputElement)
                                                                    .checked,
                                                            )
                                                        "
                                                    />
                                                    <span class="switch-track">
                                                        <span class="switch-thumb"></span>
                                                    </span>
                                                </label>
                                            </div>
                                            <div v-if="purseOn(p)" class="pause-choice">
                                                <div
                                                    class="dseg"
                                                    role="group"
                                                    :aria-label="`${p.label} window`"
                                                >
                                                    <button
                                                        v-for="c in PRESETS"
                                                        :key="c.id"
                                                        type="button"
                                                        :class="{
                                                            on: chipOn(p, c.id),
                                                        }"
                                                        :aria-pressed="chipOn(p, c.id)"
                                                        @click="choosePreset(p, c.id)"
                                                    >
                                                        {{ c.label }}
                                                    </button>
                                                </div>
                                                <div v-if="showDates(p)" class="pause-dates">
                                                    <label>
                                                        From
                                                        <input
                                                            type="date"
                                                            v-model="values[p.from]"
                                                            :aria-label="`${p.label}: self-funded from`"
                                                        />
                                                    </label>
                                                    <label>
                                                        Until
                                                        <input
                                                            type="date"
                                                            v-model="values[p.to]"
                                                            :aria-label="`${p.label}: self-funded until`"
                                                        />
                                                    </label>
                                                </div>
                                            </div>
                                        </div>
                                    </div>
                                    <p class="help">
                                        Switch it off and the purse keeps buying with its allowance.
                                    </p>
                                </div>
                                <SettingField
                                    id="pause_reason"
                                    label="Pause note"
                                    v-model="values.pause_reason"
                                    placeholder="why these purses are self-funded"
                                    help="Shown on the Suggestions page while a window is open."
                                />
                            </div>
                        </div>
                        <div v-if="tab === 'risk'" class="formcard">
                            <h3>Entry pricing</h3>
                            <p class="lead">
                                A suggestion must be placeable when it arrives. A now order is the
                                quote plus a small allowance, so it fills despite a few minutes of
                                drift; a resting limit may sit further away, but only this far.
                            </p>
                            <div class="formgrid">
                                <SettingField
                                    id="entry_slippage_pct"
                                    label="Allowance on a now order"
                                    unit="%"
                                    type="number"
                                    step="0.05"
                                    min="0"
                                    max="1"
                                    v-model="values.entry_slippage_pct"
                                    help="Added to a buy and subtracted from a sell, so the limit is marketable. The order fills at the best price, not at this ceiling."
                                />
                                <SettingField
                                    id="limit_band_atr"
                                    label="Resting limit, at most"
                                    unit="ATR"
                                    type="number"
                                    step="0.5"
                                    min="0.5"
                                    max="10"
                                    v-model="values.limit_band_atr"
                                    help="How far a long-term limit may sit from the quote. Beyond two ATRs it is a wish, not an order."
                                />
                                <SettingField
                                    id="stcg_tax_pct"
                                    label="Short-term tax"
                                    unit="%"
                                    type="number"
                                    step="0.5"
                                    min="0"
                                    max="60"
                                    v-model="values.stcg_tax_pct"
                                    help="Paid on a gain from a sale inside the long-term window. A short trade is not profit until this is cleared."
                                />
                                <SettingField
                                    id="ltcg_tax_pct"
                                    label="Long-term tax"
                                    unit="%"
                                    type="number"
                                    step="0.5"
                                    min="0"
                                    max="60"
                                    v-model="values.ltcg_tax_pct"
                                    help="Paid on the part of the year's long-term gains above the allowance. It is one allowance for the whole book, not per stock."
                                />
                                <SettingField
                                    id="ltcg_exempt"
                                    label="Long-term allowance, per year"
                                    :unit="data.currency"
                                    type="number"
                                    step="5000"
                                    min="0"
                                    v-model="values.ltcg_exempt"
                                    help="The year's long-term gains below this are not taxed. Applied once across every holding, not once per name."
                                />
                                <SettingField
                                    id="ltcg_after_months"
                                    label="Long-term after"
                                    unit="months"
                                    type="number"
                                    step="1"
                                    min="1"
                                    max="60"
                                    v-model="values.ltcg_after_months"
                                    help="How long a holding must be kept to reach the long-term rate. Listed shares are twelve months."
                                />
                            </div>
                        </div>
                        <div v-if="tab === 'cadence'" class="formcard">
                            <h3>What the short-term scan may offer</h3>
                            <p class="lead">
                                The filters a name must clear before it reaches the trade list.
                            </p>
                            <div class="formgrid">
                                <SettingField
                                    id="scan_min_price"
                                    label="Price floor"
                                    :unit="data.currency"
                                    type="number"
                                    step="1"
                                    v-model="values.scan_min_price"
                                    help="Below this, a single tick is a large part of the move. Micro-caps at ₹1–₹4 are not tradeable at this size."
                                />
                                <SettingField
                                    id="scan_min_turnover"
                                    label="Turnover floor, per day"
                                    unit="lakh"
                                    type="number"
                                    step="1"
                                    v-model="values.scan_min_turnover"
                                    help="The day's traded value a candidate must reach, in whole lakh — 1 lakh is 1,00,000, so 100 lakh is 1 crore. Ten lakh is a thin small cap; a thousand crore is a handful of names a day."
                                />
                                <SettingField
                                    id="scan_locked_pct"
                                    label="Locked at the circuit at"
                                    unit="% up"
                                    type="number"
                                    step="0.5"
                                    v-model="values.scan_locked_pct"
                                    help="A stock this far up is pinned at its 20% band: no fill is available at any price you name."
                                />
                                <SettingField
                                    id="scan_max_offers"
                                    label="Names offered, at most"
                                    unit="names"
                                    type="number"
                                    step="1"
                                    min="3"
                                    max="30"
                                    v-model="values.scan_max_offers"
                                    help="How many survivors reach the plan. Each is re-quoted at the minute the plan is asked, so a shorter list is a cheaper and fresher one."
                                />
                            </div>
                        </div>
                        <div v-if="tab === 'cadence'" class="formcard">
                            <h3>Plan run times</h3>
                            <p class="lead">
                                When each purse may ask, in IST. Stocks and funds price once a day,
                                so they ask in days; the short-term book asks inside the ranges you
                                give it, every so many minutes. A newer plan replaces the one still
                                pending.
                            </p>
                            <PlanSchedule v-model="values.plan_times" />
                        </div>
                    </form>
                </main>
            </div>
        </div>
    </template>
</template>

<style scoped>
.settings-page {
    width: 100%;
    max-width: 1180px;
    margin-inline: auto;
}
.settings-head {
    position: sticky;
    top: -24px;
    z-index: 6;
    max-width: none;
    margin: -24px 0 0;
    padding: 24px 0 0;
    background: var(--paper);
}
.saveacts {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
}
.settings {
    width: 100%;
    max-width: none;
    margin: 0;
    padding: 0 0 30px;
    align-items: start;
}
.settings-pane {
    max-width: none;
    padding-top: 0;
}
.settings :deep(.tabs) {
    align-self: start;
    margin-top: 0;
    position: static;
}
@media (max-width: 900px) {
    .settings-head {
        top: -16px;
        margin-top: -16px;
        padding-top: 16px;
    }
    .settings-head .pg-side {
        display: block;
        margin-top: 10px;
    }
    .settings {
        padding: 0 0 24px;
    }
    .settings :deep(.tabs) {
        position: static;
    }
    .saveacts {
        justify-content: flex-start;
    }
}
.notif-service {
    border-top: 1px solid var(--rule-subtle);
    padding-top: 16px;
}
.notif-service:first-of-type {
    border-top: 0;
    padding-top: 0;
}
.notif-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
}
.notif-name {
    font-size: 13px;
    font-weight: 500;
}
.notif-note {
    margin-left: 8px;
    font-size: 11px;
    color: var(--ink-tertiary);
}
.notif-fields {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 16px 18px;
    margin-top: 10px;
}
.notif-fields .wide {
    grid-column: 1 / -1;
}
.pause-row {
    padding: 12px 0;
    border-bottom: 1px solid var(--rule-subtle);
}
.pause-row:last-child {
    border-bottom: 0;
}
.pause-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
}
.pause-name {
    font-size: 13px;
    font-weight: 500;
}
.pause-choice {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    margin-top: 10px;
}
.pause-dates {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    font-size: 11px;
    color: var(--ink-tertiary);
}
.pause-dates label {
    display: flex;
    align-items: center;
    gap: 6px;
}
.formcard .field .pause-dates input {
    width: auto;
    max-width: 150px;
}
.switch {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 11px;
    color: var(--ink-secondary);
    cursor: pointer;
    user-select: none;
    position: relative;
}
.switch input {
    position: absolute;
    width: 1px;
    height: 1px;
    opacity: 0;
    pointer-events: none;
}
.switch-track {
    position: relative;
    width: 34px;
    height: 18px;
    flex: 0 0 auto;
    border-radius: var(--radius-pill);
    border: 1px solid var(--rule-strong);
    background: var(--paper-inset);
    transition: background 0.15s ease;
}
.switch-thumb {
    position: absolute;
    top: 1px;
    left: 1px;
    width: 14px;
    height: 14px;
    border-radius: 50%;
    background: var(--paper-raised);
    border: 1px solid var(--rule-strong);
    transition: transform 0.15s ease;
}
.switch input:checked + .switch-track {
    background: var(--ink);
    border-color: var(--ink);
}
.switch input:checked + .switch-track .switch-thumb {
    transform: translateX(16px);
    background: var(--paper);
    border-color: var(--ink);
}
.switch input:focus-visible + .switch-track {
    outline: 2px solid var(--rule-focus);
    outline-offset: 2px;
}
@media (max-width: 640px) {
    .notif-fields {
        grid-template-columns: 1fr;
    }
    .pause-head {
        align-items: flex-start;
    }
    .pause-choice .dseg {
        display: flex;
        width: 100%;
    }
    .pause-choice .dseg button {
        flex: 1;
        padding: 6px 6px;
        font-size: 11px;
    }
    .formcard .field .pause-dates input {
        max-width: none;
    }
}
</style>
