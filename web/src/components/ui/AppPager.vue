<script setup lang="ts">
/**
 * Paging a list: the range on screen, how many per page, and the two steps either side. The page
 * itself owns the query string, so this only reports where the reader asked to go.
 */
import { computed } from "vue";

const props = withDefaults(
    defineProps<{
        offset: number;
        limit: number;
        total: number;
        /** The thing being counted, for the page-size control's label. */
        unit?: string;
        /** Appended to the range, e.g. "filtered". */
        note?: string;
        sizes?: number[];
    }>(),
    { unit: "Rows", note: "", sizes: () => [25, 50, 100] },
);
const emit = defineEmits<{ page: [number]; size: [number] }>();

const rangeText = computed(() => {
    if (props.total === 0) return "0 of 0";
    const end = Math.min(props.offset + props.limit, props.total);
    return `Showing ${props.offset + 1}–${end} of ${props.total}${
        props.note ? ` · ${props.note}` : ""
    }`;
});
</script>

<template>
    <div class="pager">
        <span>{{ rangeText }}</span>
        <span class="pg-right">
            <label class="pg-size">
                Show
                <select
                    :value="String(limit)"
                    :aria-label="`${unit} per page`"
                    @change="emit('size', Number(($event.target as HTMLSelectElement).value))"
                >
                    <option v-for="n in sizes" :key="n" :value="n">{{ n }} per page</option>
                </select>
            </label>
            <button
                class="d-btn d-btn-sm"
                type="button"
                :disabled="offset === 0"
                @click="emit('page', Math.max(0, offset - limit))"
            >
                Previous
            </button>
            <button
                class="d-btn d-btn-sm"
                type="button"
                :disabled="offset + limit >= total"
                @click="emit('page', offset + limit)"
            >
                Next
            </button>
        </span>
    </div>
</template>

<style scoped>
.pager {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    padding: 10px 16px;
    border-top: 1px solid var(--rule-subtle);
    background: var(--paper-soft);
    font-size: 11px;
    color: var(--ink-tertiary);
}
@media (max-width: 700px) {
    .pager {
        gap: var(--space-2) var(--space-3);
    }
}
.pg-right {
    display: flex;
    align-items: center;
    gap: 6px;
}
.pg-size {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-right: 4px;
}
.pg-size select {
    min-height: 28px;
    padding: 2px 22px 2px 8px;
    font-family: var(--font-ledger);
    font-size: 11px;
    background-size: 10px 10px;
    background-position: right 6px center;
}
</style>
