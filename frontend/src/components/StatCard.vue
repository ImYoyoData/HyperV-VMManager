<script setup lang="ts">
defineProps<{
  label: string;
  value: string | number;
  hint?: string;
  tone?: "blue" | "green" | "amber" | "violet";
}>();
</script>

<template>
  <div class="stat-card" :data-tone="tone || 'blue'">
    <div class="stat-top">
      <div class="stat-label">{{ label }}</div>
      <span class="stat-icon">
        <slot name="icon" />
      </span>
    </div>
    <div class="stat-value">{{ value }}</div>
    <div v-if="hint" class="stat-hint">{{ hint }}</div>
  </div>
</template>

<style scoped>
.stat-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.stat-icon {
  width: 32px;
  height: 32px;
  flex: 0 0 32px;
  border-radius: 9px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--icon-bg);
  color: var(--icon-fg);
}

.stat-card[data-tone="green"] .stat-icon {
  background: var(--ok-bg);
  color: var(--success);
}

.stat-card[data-tone="amber"] .stat-icon {
  background: var(--amber-bg);
  color: var(--warning);
}

.stat-card[data-tone="violet"] .stat-icon {
  background: var(--net-purple-bg);
  color: var(--net-purple-fg);
}
</style>
