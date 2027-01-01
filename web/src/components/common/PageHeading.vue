<template>
  <header class="page-heading">
    <div class="page-label">
      <h1>{{ title }}</h1>
      <p v-if="description">{{ description }}</p>
    </div>
    <div v-if="$slots.default" class="heading-actions"><slot /></div>
  </header>
</template>

<script setup>
defineProps({
  title: { type: String, required: true },
  description: String
})
</script>

<style scoped>
.page-heading, .heading-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
}
.page-heading {
  justify-content: space-between;
  margin-bottom: var(--ui-gap);
  min-height: 32px;
  gap: 8px var(--ui-gap);
}
.page-label {
  flex: 1 1 min(280px, 100%);
  min-width: 0;
  overflow-wrap: anywhere;
}
.page-label p {
  font-size: 13px;
  font-weight: 400;
  line-height: 1.5;
  color: var(--ui-muted);
  margin: 4px 0 0;
}
h1 {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  line-height: 1.4;
  color: var(--ui-text);
}
.heading-actions {
  min-width: 0;
  max-width: 100%;
  gap: 8px;
}
.heading-actions :deep(.el-button > span) {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.heading-actions :deep(.el-button + .el-button) { margin-left: 0; }
@media (max-width: 640px) {
  .page-label { display: contents; }
  .page-label p { order: 1; flex-basis: 100%; margin: 0; }
  .heading-actions :deep(.el-button) { padding-inline: 10px; }
}
</style>
