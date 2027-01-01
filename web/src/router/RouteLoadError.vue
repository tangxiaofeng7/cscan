<template>
  <section class="route-load-error" role="alert">
    <p>{{ $t('common.loadFailed') }}</p>
    <button type="button" @click="retry">{{ $t('readState.retry') }}</button>
  </section>
</template>

<script setup>
function retry() {
  window.location.reload()
}
</script>

<style scoped>
.route-load-error {
  margin: 15vh auto;
  text-align: center;
  color: var(--el-text-color-primary);
}
.route-load-error button {
  cursor: pointer;
  padding: 0.5rem 1rem;
}
</style>
