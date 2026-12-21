<script setup lang="ts">
import { computed, onMounted, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { proxyAddress } from '@/components/admin/proxy/proxyCatalog'
import { liteProxiesAPI, type LiteProxyNode } from '@/api/liteProxies'

const choice = defineModel<number | null>({ required: true })
const { t } = useI18n()
const nodes = shallowRef<LiteProxyNode[]>([])
const loading = shallowRef(false)
const failed = shallowRef(false)
const missing = computed(() => choice.value != null && choice.value > 0 && !nodes.value.some(n => n.id === choice.value))

async function load() {
  loading.value = true
  failed.value = false
  try {
    const { items } = await liteProxiesAPI.list()
    nodes.value = items.filter(n => n.status === 'active')
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div data-testid="account-proxy">
    <label class="block">
      <span class="input-label">{{ t('admin.accounts.liteProxy.title') }}</span>
      <select v-model="choice" class="input w-full" :disabled="loading">
        <option :value="0">{{ t('admin.accounts.liteProxy.inherit') }}</option>
        <option :value="-1">{{ t('admin.accounts.liteProxy.direct') }}</option>
        <option v-if="missing" :value="choice" disabled>{{ t('admin.accounts.liteProxy.assigned') }} #{{ choice }}</option>
        <option v-for="node in nodes" :key="node.id" :value="node.id">
          {{ node.name }} ({{ node.protocol.toUpperCase() }} · {{ proxyAddress(node) }})
        </option>
      </select>
    </label>
    <p v-if="failed" class="input-hint text-red-600" role="alert">
      {{ t('admin.accounts.liteProxy.failed') }}
      <button type="button" class="underline" @click="load">{{ t('admin.accounts.liteProxy.retry') }}</button>
    </p>
    <p v-else-if="missing && !loading" class="input-hint text-amber-700" role="alert">
      {{ t('admin.accounts.liteProxy.unavailable') }}
    </p>
    <p v-else class="input-hint">
      {{ t('admin.accounts.liteProxy.hint') }}
    </p>
  </div>
</template>
