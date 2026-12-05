<script setup lang="ts">
/** A segmented choice: one option is on at a time, and each one says whether it is. */
import type { Component } from "vue";

withDefaults(
    defineProps<{
        modelValue: string;
        options: { value: string; label: string; icon?: Component }[];
        label?: string;
        tabs?: boolean;
    }>(),
    { label: "", tabs: false },
);

const emit = defineEmits<{ "update:modelValue": [string] }>();
</script>

<template>
    <div class="seg" :class="{ tabs }" role="group" :aria-label="label || undefined">
        <button
            v-for="o in options"
            :key="o.value"
            type="button"
            class="seg-btn"
            :class="{ on: o.value === modelValue }"
            :aria-pressed="o.value === modelValue"
            :aria-label="o.icon ? o.label : undefined"
            :title="o.icon ? o.label : undefined"
            @click="emit('update:modelValue', o.value)"
        >
            <component
                :is="o.icon"
                v-if="o.icon"
                :size="14"
                :stroke-width="1.9"
                aria-hidden="true"
            />
            <template v-else>{{ o.label }}</template>
        </button>
    </div>
</template>

<style scoped>
.seg {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
}
.seg-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    height: 26px;
    padding: 0 10px;
    border: 1px solid var(--rule);
    border-radius: var(--radius-pill);
    background: var(--paper-raised);
    color: var(--ink-secondary);
    font: inherit;
    font-size: 11px;
    cursor: pointer;
    white-space: nowrap;
}
.seg-btn:hover {
    color: var(--ink);
    border-color: var(--rule-strong);
}
.seg-btn.on {
    background: var(--ink);
    border-color: var(--ink);
    color: var(--paper-raised);
    font-weight: 600;
}
.seg-btn:focus-visible {
    outline: 2px solid var(--rule-focus);
    outline-offset: 1px;
}
.seg.tabs {
    flex-wrap: nowrap;
    gap: 2px;
    padding: 2px;
    background: var(--paper);
    border: 1px solid var(--rule-subtle);
    border-radius: var(--radius-pill);
}
.seg.tabs .seg-btn {
    height: 22px;
    padding: 0 9px;
    border: 0;
    background: transparent;
    color: var(--ink-tertiary);
    font-size: 10.5px;
}
.seg.tabs .seg-btn:hover {
    color: var(--ink);
    background: var(--paper-soft);
}
.seg.tabs .seg-btn.on,
.seg.tabs .seg-btn.on:hover {
    background: var(--ink);
    color: var(--paper-raised);
}
@media (max-width: 900px) {
    .seg {
        gap: 9px;
    }
    .seg-btn {
        height: 24px;
        padding: 0 8px;
        font-size: 10px;
    }
    .seg.tabs .seg-btn {
        height: 24px;
        padding: 0 9px;
    }
}
</style>
