<template>
  <section class="grant-review">
    <h3>{{ t('grants.reviewTitle') }}</h3>
    <dl>
      <dt>{{ t('user.tokenName') }}</dt>
      <dd><bdi>{{ review.payload.name }}</bdi></dd>
      <dt>{{ t('user.tokenExpires') }}</dt>
      <dd>{{ review.payload.expiresAt ? formatTime(review.payload.expiresAt) : t('user.tokenPermanent') }}</dd>
      <dt>{{ t('grants.range') }}</dt>
      <dd v-if="review.organizations.length">
        <el-tag v-for="org in review.organizations" :key="org.id" :title="org.id" effect="plain">{{ org.name }}</el-tag>
      </dd>
      <dd v-else>{{ t('grants.account') }}</dd>
      <dt>{{ t('apiTokens.access') }}</dt>
      <dd>{{ review.payload.scopes.map(scopeLabel).join(t('grants.separator')) }}</dd>
    </dl>
    <el-alert :type="review.organizations.length ? 'info' : 'warning'" :closable="false" show-icon
      :title="t(review.organizations.length ? 'grants.reviewHint' : 'grants.accountHint')" />
    <h3>{{ t('apiTokens.coverage', { count: review.routes.length }) }}</h3>
    <div class="route-preview" tabindex="0" :aria-label="t('grants.endpoints')">
      <code v-for="route in review.routes" :key="route">{{ route }}</code>
    </div>
  </section>
</template>

<script setup>
import { useI18n } from 'vue-i18n'

defineProps({ review: { type: Object, required: true }, formatTime: Function, scopeLabel: Function })
const { t } = useI18n()
</script>

<style scoped>
.grant-review { font-size: 14px; color: var(--ui-text); }
h3 { margin: 18px 0 10px; font-size: 15px; font-weight: 600; }
dl { display: grid; grid-template-columns: minmax(74px, 22%) minmax(0, 1fr); gap: 14px; padding: 16px;
  border: 1px solid var(--ui-border); border-radius: var(--ui-radius); margin: 0 0 14px; line-height: 1.6; }
dt { color: var(--ui-muted); }
dd { margin: 0; display: flex; gap: 6px; flex-wrap: wrap; overflow-wrap: anywhere; }
.el-tag { max-width: 100%; white-space: normal; height: auto; padding-block: 4px; }
.route-preview { max-height: 290px; overflow: auto; border-radius: var(--ui-radius); background: var(--el-fill-color-lighter); padding: 8px 12px; }
code { display: block; font-size: 12px; line-height: 2; overflow-wrap: anywhere; }
</style>
