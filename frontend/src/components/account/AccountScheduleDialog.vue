<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores/app'
import { scheduleDays, type AccountListItem, type AccountSchedule } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ account: AccountListItem }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const { t } = useI18n()
const appStore = useAppStore()
const initial = props.account.extra?.account_schedule
const enabled = ref(initial?.enabled ?? false)
const start = ref(initial?.start ?? '09:00')
const end = ref(initial?.end ?? '18:00')
const days = ref<AccountSchedule['days']>([...(initial?.days ?? scheduleDays)])
const saving = ref(false)
const error = ref('')
const overnight = computed(() => start.value && end.value && end.value < start.value)
const invalid = computed(() => {
  if (!enabled.value) return ''
  if (!days.value.length) return t('admin.accounts.schedule.chooseDay')
  if (!start.value || !end.value || start.value === end.value) return t('admin.accounts.schedule.chooseTime')
  return ''
})

async function save() {
  if (saving.value || invalid.value) return
  saving.value = true
  error.value = ''
  // Keep the saved hours when turning the rule off, even if a draft was incomplete.
  const rule = enabled.value
    ? { enabled: true, days: scheduleDays.filter(day => days.value.includes(day)), start: start.value, end: end.value }
    : initial && { ...initial, enabled: false }
  try {
    const result = await adminAPI.accounts.bulkUpdate([props.account.id], { extra: { account_schedule: rule } })
    if (result.success !== 1 || result.failed) {
      error.value = result.results?.[0]?.error || t('admin.accounts.schedule.failed')
      return
    }
    appStore.showSuccess(t('admin.accounts.schedule.saved'))
    emit('saved')
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('admin.accounts.schedule.failed'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseDialog show :title="t('admin.accounts.schedule.title')" width="narrow" :show-close-button="!saving"
    @close="!saving && emit('close')">
    <form id="account-schedule" class="space-y-5 text-sm text-gray-800 dark:text-gray-100" @submit.prevent="save">
      <div class="flex items-center justify-between gap-3">
        <div class="min-w-0">
          <p class="truncate font-medium" :title="account.name">{{ account.name }}</p>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.schedule.timezone') }}</p>
        </div>
        <Toggle v-model="enabled" :aria-label="t('admin.accounts.schedule.enable')" :disabled="saving" />
      </div>
      <p class="text-sm leading-relaxed text-gray-600 dark:text-gray-300">{{ t('admin.accounts.schedule.hint') }}</p>
      <fieldset v-if="enabled" :disabled="saving" class="min-w-0 space-y-4">
        <div>
          <div class="mb-2 flex items-center justify-between gap-2">
            <span class="font-medium">{{ t('admin.accounts.schedule.repeat') }}</span>
            <div class="flex gap-3 text-xs font-medium text-primary-700 dark:text-primary-300">
              <button type="button" @click="days = [...scheduleDays]">{{ t('admin.accounts.schedule.daily') }}</button>
              <button type="button" @click="days = scheduleDays.slice(0, 5)">{{ t('admin.accounts.schedule.weekdays') }}</button>
            </div>
          </div>
          <div class="grid grid-cols-7 gap-1">
            <label v-for="day in scheduleDays" :key="day" class="cursor-pointer">
              <input v-model="days" type="checkbox" :value="day" class="peer sr-only" />
              <span class="flex h-10 items-center justify-center rounded-lg border border-gray-200 text-xs font-medium text-gray-500 peer-checked:border-primary-500 peer-checked:bg-primary-50 peer-checked:text-primary-800 peer-focus-visible:ring-2 peer-focus-visible:ring-primary-500 dark:border-dark-600 dark:text-gray-400 dark:peer-checked:bg-primary-900/40 dark:peer-checked:text-primary-200">
                {{ t(`admin.accounts.schedule.days.${day}`) }}
              </span>
            </label>
          </div>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <label class="min-w-0">
            <span class="input-label">{{ t('admin.accounts.schedule.start') }}</span>
            <input v-model="start" type="time" required class="input min-w-0 tabular-nums" />
          </label>
          <label class="min-w-0">
            <span class="input-label">
              {{ t('admin.accounts.schedule.end') }}
              <span v-if="overnight" class="ml-1 text-primary-600 dark:text-primary-300">{{ t('admin.accounts.schedule.tomorrow') }}</span>
            </span>
            <input v-model="end" type="time" required class="input min-w-0 tabular-nums" />
          </label>
        </div>
        <p v-if="overnight" class="input-hint">{{ t('admin.accounts.schedule.overnight') }}</p>
        <p v-if="!account.schedulable" class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.accounts.schedule.manualPause') }}</p>
      </fieldset>
      <p v-if="invalid || error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ invalid || error }}</p>
    </form>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="saving" @click="emit('close')">{{ t('common.cancel') }}</button>
      <button type="submit" form="account-schedule" class="btn btn-primary" :disabled="saving || !!invalid || (!initial?.enabled && !enabled)">
        {{ t(saving ? 'common.saving' : 'common.save') }}
      </button>
    </template>
  </BaseDialog>
</template>
