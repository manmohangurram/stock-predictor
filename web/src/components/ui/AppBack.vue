<script setup lang="ts">
/** The one back control: it returns to the page the reader came from, never to a guessed place. */
import { useRouter } from "vue-router";

const router = useRouter();

const back = (): void => {
    if (window.history.length > 1) router.back();
    else router.push("/");
};
</script>

<template>
    <button class="back" type="button" @click="back()">← Back</button>
</template>

<style scoped>
.back {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-bottom: 10px;
    padding: 0;
    border: 0;
    background: none;
    color: var(--ink-secondary);
    font: inherit;
    font-size: 12px;
    cursor: pointer;
}
.back:hover {
    color: var(--brand);
}
</style>
