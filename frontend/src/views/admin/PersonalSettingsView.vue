<template>
  <AppLayout>
    <section class="mx-auto max-w-3xl space-y-5">
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '异常自动补登' : 'Automatic sign-in recovery' }}</h2>
        <form v-if="automation" class="mt-4 space-y-4 text-sm dark:text-gray-200" @submit.prevent="saveAutomation">
          <label class="flex cursor-pointer items-start gap-2">
            <input v-model="automation.auto_relogin_enabled" data-testid="auto-relogin-enabled" type="checkbox" class="mt-1 h-4 w-4 shrink-0 accent-primary-600" :disabled="savingAutomation" />
            <span>
              <span class="font-medium">{{ zh ? '开启异常自动补登' : 'Enable automatic sign-in recovery' }}</span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ zh ? '登录失效或 401 后，后台自动续期，必要时使用已保存资料重新登录。已封禁、需二验的账号会自动归类。关闭后停止启动自动补登，已开始的任务会完成，手动批量登录仍可用。' : 'After an expired login or 401, renew credentials and sign in using saved details when needed. Confirmed bans and verification requests are classified automatically. Disabling stops new automatic recovery tasks. Running tasks finish and manual batch login remains available.' }}</span>
            </span>
          </label>
          <div class="flex justify-end">
            <button type="submit" class="btn btn-primary" data-testid="save-automation" :disabled="savingAutomation">{{ t('common.save') }}</button>
          </div>
        </form>
        <p v-else-if="automationFailed" role="alert" class="mt-3 text-sm text-red-600">
          {{ zh ? '未能加载自动补登设置' : 'Could not load automatic sign-in settings' }}
          <button class="underline" @click="loadAutomation">{{ zh ? '重试' : 'Retry' }}</button>
        </p>
      </div>
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '自动降智检测' : 'Automatic degradation checks' }}</h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">
          {{ zh ? '只检查正在使用或上个周期内有请求的账号。检测后的调度处理遵循本卡片的「降智自动停止调度」设置。' : 'Check accounts with live or recent traffic. Scheduling follows the automatic pause setting in this card.' }}
        </p>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          <span class="font-medium text-gray-700 dark:text-gray-200">{{ zh ? '检测原理' : 'How it works' }}</span>
          {{ zh ? '通过音频测试判断上游是否支持音频输入。仅在上游明确拒绝音频输入时判为降智，超时、限流等情况不会判为降智。' : 'An audio test checks input support. Only an explicit rejection of audio input counts as degradation. Timeouts and rate limits do not count as degradation.' }}
        </p>
        <form v-if="audio && automation" class="mt-4 space-y-4 text-sm dark:text-gray-200" @submit.prevent="saveAudio">
          <div class="flex flex-wrap items-center gap-3">
            <label class="flex flex-1 cursor-pointer items-center gap-2">
              <input v-model="audio.enabled" data-testid="audio-enabled" type="checkbox" class="h-4 w-4 accent-primary-600" :disabled="savingAudio || savingAutomation" />
              {{ zh ? '开启自动降智检测' : 'Enable automatic degradation checks' }}
            </label>
            <label class="flex items-center gap-2">
              {{ zh ? '每' : 'Every' }}
              <input v-model.number="audio.interval_minutes" data-testid="audio-interval" class="input w-24" type="number" min="1" max="1440" step="1" :disabled="savingAudio || savingAutomation" required />
              {{ zh ? '分钟检测一次' : 'minutes' }}
            </label>
          </div>
          <label class="flex cursor-pointer items-start gap-2">
            <input v-model="automation.pause_on_degraded" data-testid="pause-on-degraded" type="checkbox" class="mt-1 h-4 w-4 shrink-0 accent-primary-600" :disabled="savingAudio || savingAutomation" />
            <span>
              <span class="font-medium">{{ zh ? '降智自动停止调度' : 'Automatically pause degraded accounts' }}</span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ zh ? '手动、批量或自动检测明确降智时，移入「降智」并停止调度。关闭后不会因检测结果暂停正在调度的账号。' : 'Pause active accounts when a manual, batch or automatic check confirms degradation. Turning this off leaves active accounts running.' }}</span>
            </span>
          </label>
          <label class="flex cursor-pointer items-start gap-2">
            <input v-model="automation.resume_on_recovery" data-testid="resume-on-recovery" type="checkbox" class="mt-1 h-4 w-4 shrink-0 accent-primary-600" :disabled="savingAudio || savingAutomation" />
            <span>
              <span class="font-medium">{{ zh ? '降智恢复后自动启用调度' : 'Resume scheduling after recovery' }}</span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">{{ zh ? '仅在「降智」分类手动发起单个或批量检测时，自动为检测正常的账号恢复调度。定时检测和其他分类下的检测不会触发。' : 'Resume scheduling only when a manual check in Degraded confirms recovery. This applies to individual and batch checks. Scheduled checks and checks in other views never resume scheduling.' }}</span>
            </span>
          </label>
          <div class="flex justify-end">
            <button type="submit" class="btn btn-primary" data-testid="save-audio" :disabled="savingAudio || savingAutomation">{{ t('common.save') }}</button>
          </div>
        </form>
        <p v-else-if="audioFailed || automationFailed" role="alert" class="mt-3 text-sm text-red-600">
          {{ zh ? '未能加载降智检测设置' : 'Could not load degradation check settings' }}
          <button class="underline" @click="loadAudio(); loadAutomation()">{{ zh ? '重试' : 'Retry' }}</button>
        </p>
      </div>
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '训练数据共享' : 'Training data sharing' }}</h2>
        <form v-if="training" class="mt-4 space-y-4 text-sm dark:text-gray-200" @submit.prevent="saveTraining">
          <label class="flex cursor-pointer items-start gap-2">
            <input v-model="trainingEnabled" data-testid="training-enabled" type="checkbox" class="mt-1 h-4 w-4 shrink-0 accent-primary-600" :disabled="savingTraining" />
            <span>
              <span class="font-medium">{{ zh ? '开启训练数据共享' : 'Enable training data sharing' }}</span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ zh ? '开启后，允许上游将对话数据用于模型训练。也许能有效减少降智率，实际效果尚未验证。仅同步并统计已登录的 OpenAI OAuth 主账号。需二验的账号须重新登录成功后才会同步。' : 'Allows the provider to use conversation data for training. Any effect on degradation rates is unverified. Only signed-in primary OpenAI OAuth accounts are counted and synced. Accounts requiring verification sync after a successful sign-in.' }}
              </span>
            </span>
          </label>
          <div class="flex flex-wrap items-center justify-between gap-3">
            <span role="status" class="text-xs tabular-nums text-gray-500 dark:text-gray-400">
              {{ zh ? '已确认' : 'Confirmed' }} {{ training.confirmed }} · {{ zh ? '待同步' : 'Pending' }} {{ training.pending }}
              <span v-if="training.failed" class="text-amber-700 dark:text-amber-300">
                · {{ zh ? '未确认' : 'Unconfirmed' }} {{ training.failed }}{{ zh ? '，再次保存可重试' : '. Save to retry.' }}
              </span>
            </span>
            <button type="submit" class="btn btn-primary" data-testid="save-training" :disabled="savingTraining">{{ t('common.save') }}</button>
          </div>
        </form>
        <p v-else-if="trainingFailed" role="alert" class="mt-3 text-sm text-red-600">
          {{ zh ? '未能加载训练数据共享设置' : 'Could not load training settings' }}
          <button class="underline" @click="loadTraining()">{{ zh ? '重试' : 'Retry' }}</button>
        </p>
      </div>
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '子代理自动分流' : 'Automatic subagent routing' }}</h2>
        <form v-if="routingEnabled !== undefined" class="mt-4 space-y-4 text-sm dark:text-gray-200" data-testid="subagent-routing-settings" @submit.prevent="saveRouting">
          <label class="flex cursor-pointer items-start gap-2">
            <input v-model="routingEnabled" data-testid="subagent-routing-enabled" type="checkbox" class="mt-1 h-4 w-4 shrink-0 accent-primary-600" :disabled="savingRouting" />
            <span>
              <span class="font-medium">{{ zh ? '将 Codex 子代理分配到不同账号' : 'Distribute Codex subagents across accounts' }}</span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ zh ? '默认关闭。开启后 Lite 会尽量将同一会话的子代理分散到可用账号，后续请求优先复用各自的账号。关闭后沿用普通会话调度。' : 'Off by default. Lite tries to spread subagents in the same session across available accounts and reuse each assignment on later requests. When off, normal session routing applies.' }}
              </span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ zh ? '并发相同时，分流优先于手动设置的账号顺序。账号可以共用，已有 WebSocket 连接和依赖原响应的续聊仍使用原账号。' : 'At equal concurrency, distribution takes priority over manual account order. Accounts can be shared. Existing WebSocket connections and follow-ups tied to a previous response keep their original account.' }}
              </span>
            </span>
          </label>
          <div class="flex justify-end">
            <button type="submit" class="btn btn-primary" :disabled="savingRouting">{{ t('common.save') }}</button>
          </div>
        </form>
        <p v-else-if="routingFailed" role="alert" class="mt-3 text-sm text-red-600">
          {{ zh ? '未能加载子代理自动分流设置' : 'Could not load subagent routing settings' }}
          <button class="underline" @click="loadRouting">{{ zh ? '重试' : 'Retry' }}</button>
        </p>
      </div>
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '视频理解' : 'Video understanding' }}</h2>
        <form v-if="videoEnabled !== undefined" class="mt-4 space-y-4 text-sm dark:text-gray-200" data-testid="video-read-settings" @submit.prevent="saveVideo">
          <label class="flex cursor-pointer items-start gap-2">
            <input v-model="videoEnabled" data-testid="video-read-enabled" type="checkbox" class="mt-1 h-4 w-4 shrink-0 accent-primary-600" :disabled="savingVideo" />
            <span>
              <span class="font-medium">{{ zh ? '启用视频理解（默认关闭）' : 'Enable video understanding (off by default)' }}</span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ zh ? '支持 video_read 的客户端可提交 MP4（最大 32 MiB）。分析时会将完整视频上传到上游，仅提取画面，不读取音轨。' : 'Clients with video_read can submit MP4 files up to 32 MiB. The full video is uploaded upstream for analysis. Only video frames are analyzed.' }}
              </span>
              <span class="mt-1 block text-xs leading-5 text-gray-500 dark:text-gray-400">
                {{ zh ? '仅适用于直连 OpenAI OAuth 账号。单独设置过的账号保持原选择，关闭此项后仍可使用单独开启的账号。' : 'Applies to direct OpenAI OAuth accounts only. Individual overrides are preserved. Accounts enabled separately can still process video when this is off.' }}
              </span>
            </span>
          </label>
          <div class="flex justify-end">
            <button type="submit" class="btn btn-primary" :disabled="savingVideo">{{ t('common.save') }}</button>
          </div>
        </form>
        <p v-else-if="videoFailed" role="alert" class="mt-3 text-sm text-red-600">
          {{ zh ? '未能加载视频理解设置' : 'Could not load video settings' }}
          <button class="underline" @click="loadVideo">{{ zh ? '重试' : 'Retry' }}</button>
        </p>
      </div>
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '行情采集间隔' : 'Market sampling interval' }}</h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">
          {{ zh ? '后台自动记录账号和接码的报价、库存。关闭页面后仍会采集，手动刷新也会记录。' : 'Prices and stock are recorded in the background, even when the page is closed. Manual refreshes also save a sample.' }}
        </p>
        <form v-if="marketMinutes != null" class="mt-4 flex items-center gap-3 text-sm dark:text-gray-200" @submit.prevent="saveMarket">
          <label class="flex items-center gap-2">
            {{ zh ? '每' : 'Every' }}
            <input v-model.number="marketMinutes" data-testid="market-interval" type="number" step="1" min="1" max="1440"
              class="input !w-24" required :disabled="savingMarket" />
            {{ zh ? '分钟采集一次' : 'minutes' }}
          </label>
          <button class="btn btn-primary ml-auto" type="submit" :disabled="savingMarket" data-testid="save-market">{{ t('common.save') }}</button>
        </form>
        <p v-else-if="marketFailed" role="alert" class="mt-3 text-sm text-red-600">
          {{ zh ? '未能加载行情设置' : 'Could not load market settings' }}
          <button class="underline" @click="loadMarket">{{ zh ? '重试' : 'Retry' }}</button>
        </p>
      </div>
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '全局 HTTP 代理' : 'Global HTTP proxy' }}</h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">
          {{ zh ? '仅对选择“继承全局”的账号生效。两项留空并保存后，这些账号将直连。' : 'Applies only to accounts inheriting the global proxy. Clear both fields and save for direct access.' }}
        </p>
        <form class="mt-4 grid grid-cols-[minmax(0,1fr)_6.5rem] items-end gap-3 sm:grid-cols-[1fr_7rem_auto]" @submit.prevent="saveProxy">
          <label class="text-sm dark:text-gray-200">{{ zh ? '主机' : 'Host' }}
            <input v-model.trim="host" class="input mt-1" autocomplete="off" placeholder="127.0.0.1" maxlength="255"
              :disabled="!proxyReady || savingProxy" :required="!!port" />
          </label>
          <label class="text-sm dark:text-gray-200">{{ zh ? '端口' : 'Port' }}
            <input v-model.number="port" class="input mt-1" type="number" min="1" max="65535" placeholder="7890"
              :disabled="!proxyReady || savingProxy" :required="!!host" />
          </label>
          <button type="submit" class="btn btn-primary" :disabled="!proxyReady || savingProxy">{{ t('common.save') }}</button>
        </form>
        <p v-if="proxyFailed" role="alert" class="mt-2 text-sm text-red-600">{{ zh ? '无法加载代理设置' : 'Could not load proxy' }}
          <button class="underline" @click="loadProxy">{{ zh ? '重试' : 'Retry' }}</button>
        </p>
        <p v-else class="mt-3 text-xs text-gray-500 dark:text-gray-400">
          {{ zh ? '使用本机代理时，直接运行 Lite 请填 127.0.0.1，通过 Docker Desktop 运行请填 host.docker.internal。' : 'For a proxy on this computer, use 127.0.0.1 when running Lite directly or host.docker.internal when running Lite in Docker Desktop.' }}
        </p>
      </div>
      <div class="card p-5 sm:p-6">
        <h2 class="font-semibold text-gray-900 dark:text-white">{{ zh ? '上游请求冷却' : 'Upstream cooldowns' }}</h2>
        <p v-if="failed" role="alert" class="my-3 text-sm text-red-600">{{ zh ? '未能加载冷却设置' : 'Could not load cooldown settings' }}</p>
        <form v-for="item in rows" :key="item.code" class="mt-4 flex flex-wrap items-center gap-3 border-t border-gray-100 pt-4 dark:border-dark-700" @submit.prevent="save(item)">
          <label class="flex flex-1 items-center gap-2 whitespace-nowrap text-sm dark:text-gray-200">
            <input v-model="item.enabled" type="checkbox" class="accent-primary-600" />
            {{ item.code === 429 ? (zh ? '限流' : 'Rate limit') : (zh ? '过载' : 'Overload') }} ({{ item.code }})
          </label>
          <label class="flex items-center gap-2 text-sm dark:text-gray-200">
            <input v-model.number="item.value" class="input w-24" :disabled="!item.enabled" type="number" min="1" step="1" required />
            {{ item.code === 429 ? (zh ? '秒' : 'sec') : (zh ? '分钟' : 'min') }}
          </label>
          <button class="btn btn-primary" type="submit" :disabled="item.saving">{{ t('common.save') }}</button>
        </form>
      </div>
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useIntervalFn, useStorage } from '@vueuse/core'
import { t } from '@/messages'
import { zh } from '@/messages/locale'
import { useAppStore } from '@/stores/app'
import { workspaceAPI } from '@/api/workspace'
import { accountAudio, type AccountAutomationSettings, type AudioSettings, type TrainingSettings } from '@/api/admin/accountAudio'
import AppLayout from '@/components/layout/AppLayout.vue'
import {
  getOverloadCooldownSettings, getRateLimit429CooldownSettings, getSubagentRoutingSettings, getVideoReadSettings,
  updateOverloadCooldownSettings, updateRateLimit429CooldownSettings, updateSubagentRoutingSettings, updateVideoReadSettings
} from '@/api/admin/settings'

const app = useAppStore()

function useSwitchSetting(
  name: string,
  read: () => Promise<{ enabled: boolean }>,
  write: (enabled: boolean) => Promise<{ enabled: boolean }>
) {
  const enabled = ref<boolean>()
  const failed = ref(false)
  const saving = ref(false)

  async function load() {
    failed.value = false
    try {
      enabled.value = (await read()).enabled
    } catch {
      enabled.value = undefined
      failed.value = true
    }
  }

  async function save() {
    if (enabled.value === undefined || saving.value) return
    saving.value = true
    try {
      enabled.value = (await write(enabled.value)).enabled
      app.showSuccess(zh.value ? name + '设置已保存' : name + ' settings saved')
    } catch {
      app.showError(zh.value ? '未能保存' + name + '设置' : 'Could not save ' + name + ' settings')
      await load()
    } finally {
      saving.value = false
    }
  }
  onMounted(load)
  return { enabled, failed, saving, load, save }
}

const { enabled: routingEnabled, failed: routingFailed, saving: savingRouting, load: loadRouting, save: saveRouting } =
  useSwitchSetting(zh.value ? '子代理自动分流' : 'Subagent routing', getSubagentRoutingSettings, updateSubagentRoutingSettings)
const { enabled: videoEnabled, failed: videoFailed, saving: savingVideo, load: loadVideo, save: saveVideo } =
  useSwitchSetting(zh.value ? '视频理解' : 'Video understanding', getVideoReadSettings, updateVideoReadSettings)

const training = ref<TrainingSettings>()
const trainingEnabled = ref(false)
const trainingFailed = ref(false)
const savingTraining = ref(false)
let checkingTraining = false
let trainingVersion = 0

async function loadTraining() {
  if (checkingTraining || savingTraining.value) return
  const version = trainingVersion
  checkingTraining = true
  try {
    const saved = await accountAudio.trainingSettings()
    if (version !== trainingVersion) return
    if (!training.value || trainingEnabled.value === training.value.enabled) trainingEnabled.value = saved.enabled
    training.value = saved
    trainingFailed.value = false
  } catch {
    trainingFailed.value = true
  } finally {
    checkingTraining = false
  }
}

async function saveTraining() {
  if (savingTraining.value || !training.value) return
  savingTraining.value = true
  trainingVersion++
  try {
    training.value = await accountAudio.saveTrainingSettings(trainingEnabled.value)
    trainingEnabled.value = training.value.enabled
    app.showSuccess(zh.value ? '训练数据共享设置已保存' : 'Training settings saved')
  } catch {
    app.showError(zh.value ? '未能保存训练数据共享设置' : 'Could not save training settings')
  } finally {
    savingTraining.value = false
  }
}
onMounted(loadTraining)
useIntervalFn(() => {
  if (!document.hidden && training.value?.pending) void loadTraining()
}, 5000)

const automation = ref<AccountAutomationSettings>()
let savedAutomation: AccountAutomationSettings
const savingAutomation = ref(false)
const automationFailed = ref(false)

async function loadAutomation() {
  automationFailed.value = false
  try {
    const settings = await accountAudio.automationSettings()
    savedAutomation = { ...settings }
    automation.value = settings
  } catch {
    automationFailed.value = true
  }
}

async function saveAutomationSettings(...keys: (keyof AccountAutomationSettings)[]) {
  if (!automation.value) return
  const changes = { ...savedAutomation }
  for (const key of keys) changes[key] = automation.value[key]
  const settings = await accountAudio.saveAutomationSettings(changes)
  savedAutomation = { ...settings }
  for (const key of keys) automation.value[key] = settings[key]
}

async function saveAutomation() {
  if (!automation.value || savingAutomation.value) return
  savingAutomation.value = true
  try {
    await saveAutomationSettings('auto_relogin_enabled')
    app.showSuccess(zh.value ? '自动补登设置已保存' : 'Automatic sign-in settings saved')
  } catch {
    app.showError(zh.value ? '未能保存自动补登设置' : 'Could not save automatic sign-in settings')
  } finally {
    savingAutomation.value = false
  }
}

onMounted(loadAutomation)

const audio = ref<AudioSettings>()
const savingAudio = ref(false)
const audioFailed = ref(false)

async function loadAudio() {
  audioFailed.value = false
  try {
    audio.value = await accountAudio.settings()
  } catch {
    audioFailed.value = true
  }
}

async function saveAudio() {
  if (!audio.value || !automation.value || savingAudio.value || savingAutomation.value) return
  savingAudio.value = true
  savingAutomation.value = true
  try {
    audio.value = await accountAudio.save(audio.value.enabled, audio.value.interval_minutes)
    await saveAutomationSettings('pause_on_degraded', 'resume_on_recovery')
    app.showSuccess(zh.value ? '降智检测设置已保存' : 'Degradation check settings saved')
  } catch {
    app.showError(zh.value ? '未能保存降智检测设置' : 'Could not save degradation check settings')
  } finally {
    savingAudio.value = false
    savingAutomation.value = false
  }
}

onMounted(loadAudio)

const marketMinutes = ref<number>()
const savedMinutes = useStorage('procurement.intervalMinutes', 10)
const savingMarket = ref(false)
const marketFailed = ref(false)
async function loadMarket() {
  marketFailed.value = false
  try {
    marketMinutes.value = (await workspaceAPI.procurementSettings()).interval_minutes
  } catch {
    marketFailed.value = true
  }
}
async function saveMarket() {
  if (marketMinutes.value == null || savingMarket.value) return
  savingMarket.value = true
  try {
    const result = await workspaceAPI.saveProcurementSettings(marketMinutes.value)
    marketMinutes.value = savedMinutes.value = result.interval_minutes
    app.showSuccess(zh.value ? '行情采集间隔已保存' : 'Sampling interval saved')
  } catch {
    app.showError(zh.value ? '未能保存行情采集间隔' : 'Could not save sampling interval')
  } finally {
    savingMarket.value = false
  }
}
onMounted(loadMarket)

type Cooldown = { code: number; enabled: boolean; value: number; saving: boolean }
const rows = ref<Cooldown[]>([])
const failed = ref(false)

const host = ref('')
const port = ref<number | ''>('')
const savingProxy = ref(false)
const proxyReady = ref(false)
const proxyFailed = ref(false)

async function loadProxy() {
  proxyFailed.value = false
  try {
    const endpoint = await workspaceAPI.proxy()
    host.value = endpoint.host
    port.value = endpoint.port || ''
    proxyReady.value = true
  } catch {
    proxyFailed.value = true
  }
}

async function saveProxy() {
  if (!proxyReady.value || savingProxy.value) return
  savingProxy.value = true
  try {
    const result = await workspaceAPI.saveProxy({ host: host.value.trim(), port: Number(port.value) })
    host.value = result.host
    port.value = result.port || ''
    app.showSuccess(zh.value ? '代理设置已保存' : 'Proxy saved')
  } catch {
    app.showError(zh.value ? '保存失败，请检查主机和端口' : 'Could not save. Check host and port.')
  } finally {
    savingProxy.value = false
  }
}

onMounted(loadProxy)

onMounted(async () => {
  try {
    const [rate, overload] = await Promise.all([getRateLimit429CooldownSettings(), getOverloadCooldownSettings()])
    rows.value = [
      { code: 429, enabled: rate.enabled, value: rate.cooldown_seconds, saving: false },
      { code: 529, enabled: overload.enabled, value: overload.cooldown_minutes, saving: false }
    ]
  } catch {
    failed.value = true
  }
})

async function save(item: Cooldown) {
  item.saving = true
  try {
    if (item.code === 429) {
      const result = await updateRateLimit429CooldownSettings({ enabled: item.enabled, cooldown_seconds: item.value })
      item.value = result.cooldown_seconds
    } else {
      const result = await updateOverloadCooldownSettings({ enabled: item.enabled, cooldown_minutes: item.value })
      item.value = result.cooldown_minutes
    }
    app.showSuccess(zh.value ? '已保存' : 'Saved')
  } catch (e) {
    app.showError((e as Error).message || (zh.value ? '保存失败' : 'Could not save'))
  } finally {
    item.saving = false
  }
}
</script>
