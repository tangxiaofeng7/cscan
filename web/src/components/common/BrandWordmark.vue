<template>
  <svg v-if="title === DEFAULT_TITLE && logo === DEFAULT_LOGO"
    class="wordmark" viewBox="0 0 214 32" fill="currentColor" role="img" :aria-label="title">
    <title>{{ title }}</title>
    <g transform="translate(7) skewX(-12)">
      <path d="M10 0H38L30 8H14L10 12V20L14 24H38L30 32H10L0 22V10Z"/>
      <path transform="translate(38)" d="M9 0H38L30 8H12L10 10L12 12H31L37 18V24L29 32H-1L7 24H25L27 22L25 20H6L0 14V9Z"/>
      <path transform="translate(80)" d="M10 0H38L30 8H14L10 12V20L14 24H38L30 32H10L0 22V10Z"/>
      <path transform="translate(119)" d="M0 32 16 0H28L44 32H33L22 9 11 32Z"/>
      <path transform="translate(119)" fill="#ff1832" d="M15.5 32 22 18.5 28.5 32Z"/>
      <path transform="translate(168)" d="M0 32V0H10L29 18V0H39V32H29L10 14V32Z"/>
    </g>
  </svg>
  <template v-else>{{ title }}</template>
</template>

<script setup>
import { DEFAULT_LOGO, DEFAULT_TITLE } from '@/stores/branding'

defineProps({
  title: { type: String, required: true },
  logo: { type: String, required: true }
})
</script>

<style scoped>
.wordmark {
  display: block;
  width: 5.7em;
  max-width: 100%;
  height: auto;
}
</style>
