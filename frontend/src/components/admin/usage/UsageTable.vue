<template>
  <div :class="flat ? '' : 'card overflow-hidden'">
    <div
      v-if="showIpGeoToolbar"
      class="flex items-center justify-end gap-2 border-b border-gray-200 px-4 py-2 dark:border-dark-700"
    >
      <span v-if="pendingIpCount > 0" class="text-xs text-gray-500 dark:text-gray-400">
        {{ t('usage.ipGeo.pending', { count: pendingIpCount }) }}
      </span>
      <button
        type="button"
        class="inline-flex items-center gap-1 rounded px-2 py-1 text-xs font-medium text-primary-600 transition-colors hover:bg-primary-50 disabled:cursor-not-allowed disabled:opacity-50 dark:text-primary-400 dark:hover:bg-primary-900/30"
        :disabled="ipGeoBatchLoading || pendingIpCount === 0"
        @click="handleBatchFetchIpGeo"
      >
        {{ ipGeoBatchLoading ? t('usage.ipGeo.batchFetching') : t('usage.ipGeo.batchFetch') }}
      </button>
    </div>
    <div class="overflow-auto">
      <DataTable
        :columns="tableColumns"
        :data="data"
        :loading="loading"
        :server-side-sort="serverSideSort"
        :default-sort-key="defaultSortKey"
        :default-sort-order="defaultSortOrder"
        @sort="(key, order) => $emit('sort', key, order)"
      >
        <template #cell-user="{ row }">
          <div class="text-sm">
            <button
              v-if="row.user?.email"
              class="font-medium text-primary-600 underline decoration-dashed underline-offset-2 transition-colors hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
              @click="$emit('userClick', row.user_id, row.user?.email)"
              :title="t('admin.usage.clickToViewBalance')"
            >
              {{ row.user.email }}
            </button>
            <span v-else class="font-medium text-gray-900 dark:text-white">-</span>
            <span v-if="row.user?.deleted_at" class="ml-1 inline-flex items-center rounded px-1 py-px text-[10px] font-medium leading-tight bg-rose-100 text-rose-600 ring-1 ring-inset ring-rose-200 dark:bg-rose-500/20 dark:text-rose-400 dark:ring-rose-500/30">
              {{ t('admin.usage.userDeletedBadge') }}
            </span>
            <span class="ml-1 text-gray-500 dark:text-gray-400">#{{ row.user_id }}</span>
          </div>
        </template>

        <template #cell-username="{ row }">
          <span v-if="row.user?.username?.trim()" class="text-sm text-gray-900 dark:text-white">{{ row.user.username.trim() }}</span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-api_key="{ row }">
          <span class="block max-w-36 truncate text-sm text-gray-900 dark:text-white" :title="row.api_key?.name">
            {{ row.api_key?.name || (row.api_key_id ? '#' + row.api_key_id : '-') }}
          </span>
        </template>

        <template #cell-account="{ row }">
          <span class="block max-w-48 truncate text-sm text-gray-900 dark:text-white" :title="row.account_name || row.account?.name">
            {{ row.account_name || row.account?.name || (row.account_id ? '#' + row.account_id : '-') }}
          </span>
        </template>

        <template #cell-model="{ row }">
          <div class="space-y-0.5 text-xs">
            <div v-if="row.model_mapping_chain && row.model_mapping_chain.includes('→')" class="space-y-0.5">
              <div v-for="(step, i) in row.model_mapping_chain.split('→')" :key="i"
                   class="break-all"
                   :class="i === 0 ? 'font-medium text-gray-900 dark:text-white' : 'text-gray-500 dark:text-gray-400'"
                   :style="i > 0 ? `padding-left: ${i * 0.75}rem` : ''">
                <span v-if="i > 0" class="mr-0.5">↳</span>{{ step }}
              </div>
            </div>
            <div v-else-if="row.upstream_model && row.upstream_model !== row.model" class="space-y-0.5">
              <div class="break-all font-medium text-gray-900 dark:text-white">
                {{ row.model }}
              </div>
              <div class="break-all text-gray-500 dark:text-gray-400">
                <span class="mr-0.5">↳</span>{{ row.upstream_model }}
              </div>
            </div>
            <div v-else-if="row.response_model && row.response_model !== row.model" class="space-y-0.5">
              <div class="break-all font-medium text-gray-900 dark:text-white">
                {{ row.model }}
              </div>
              <div class="break-all text-gray-500 dark:text-gray-400" :title="t('usage.responseModel')">
                <span class="mr-0.5">↳</span>{{ row.response_model }}
              </div>
            </div>
            <span v-else class="font-medium text-gray-900 dark:text-white">{{ row.model }}</span>
            <div
              v-if="row.upstream_model_mismatch === true && row.upstream_response_model"
              class="break-all pl-3 text-[11px]"
              :class="isLikelyModelVariant(row) ? 'text-amber-600 dark:text-amber-400' : 'text-orange-600 dark:text-orange-400'"
              :title="modelAuditTitle(row)"
            >
              <span class="mr-1">↳ {{ t('usage.upstreamResponseModel') }}:</span>{{ row.upstream_response_model }}
              <span
                class="ml-1 inline-flex rounded px-1 py-px text-[10px] font-medium ring-1 ring-inset"
                :class="isLikelyModelVariant(row)
                  ? 'bg-amber-50 text-amber-700 ring-amber-200 dark:bg-amber-500/10 dark:text-amber-300 dark:ring-amber-500/30'
                  : 'bg-orange-50 text-orange-700 ring-orange-200 dark:bg-orange-500/10 dark:text-orange-300 dark:ring-orange-500/30'"
              >
                {{ isLikelyModelVariant(row) ? t('usage.modelVariant') : t('usage.modelMismatch') }}
              </span>
            </div>
          </div>
        </template>

        <template #cell-reasoning_effort="{ row }">
          <div v-if="hasReasoningEffortMapping(row)" data-testid="reasoning-effort-cell" class="space-y-0.5 text-xs">
            <div class="font-medium text-gray-900 dark:text-white">
              {{ formatReasoningEffort(row.reasoning_effort) }}
            </div>
            <div class="text-gray-500 dark:text-gray-400">
              <span class="mr-0.5">↳</span>{{ formatReasoningEffort(row.upstream_reasoning_effort) }}
            </div>
          </div>
          <span v-else data-testid="reasoning-effort-cell" class="text-sm text-gray-900 dark:text-white">
            {{ formatReasoningEffort(row.reasoning_effort) }}
          </span>
        </template>

        <template #cell-endpoint="{ row }">
          <div class="max-w-48 space-y-1 whitespace-normal text-xs">
            <div class="break-all text-gray-700 dark:text-gray-300">
              <span class="font-medium text-gray-500 dark:text-gray-400">{{ t('usage.inbound') }}:</span>
              <span class="ml-1">{{ row.inbound_endpoint?.trim() || '-' }}</span>
            </div>
            <div v-if="showUpstreamEndpoint" class="break-all text-gray-700 dark:text-gray-300">
              <span class="font-medium text-gray-500 dark:text-gray-400">{{ t('usage.upstream') }}:</span>
              <span class="ml-1">{{ row.upstream_endpoint?.trim() || '-' }}</span>
            </div>
          </div>
        </template>

        <template #cell-group="{ row }">
          <span v-if="row.group?.name || row.group_id" :title="row.group?.name" class="inline-block max-w-36 truncate rounded px-2 py-0.5 text-xs font-medium bg-indigo-100 text-indigo-800 dark:bg-indigo-900 dark:text-indigo-200">
            {{ row.group?.name || '#' + row.group_id }}
          </span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-stream="{ row }">
          <div class="flex flex-wrap items-center gap-1">
            <span data-testid="request-type-badge" class="inline-flex items-center rounded px-2 py-0.5 text-xs font-medium" :class="getRequestTypeBadgeClass(row)">
              {{ getRequestTypeLabel(row) }}
            </span>
            <span
              v-if="row.native_compaction_v2"
              data-testid="native-compaction-badge"
              class="inline-flex items-center rounded bg-teal-100 px-2 py-0.5 text-xs font-medium text-teal-800 dark:bg-teal-900 dark:text-teal-200"
            >
              {{ t('usage.nativeCompactionV2') }}
            </span>
          </div>
        </template>

        <template #cell-billing_mode="{ row }">
          <span class="inline-flex items-center rounded px-2 py-0.5 text-xs font-medium" :class="getBillingModeBadgeClass(getDisplayBillingMode(row))">
            {{ getBillingModeLabel(getDisplayBillingMode(row), t) }}
          </span>
        </template>

        <template #cell-tokens="{ row }">
          <!-- 图片生成请求（仅按次计费时显示图片格式） -->
          <div v-if="isImageUsage(row)" class="flex items-center gap-1.5">
            <svg class="h-4 w-4 text-indigo-500" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z" />
            </svg>
            <span class="font-medium text-gray-900 dark:text-white">{{ row.image_count }}{{ t('usage.imageUnit') }}</span>
            <span class="text-gray-400">({{ formatImageBillingSize(row, t) }})</span>
          </div>
          <!-- Token 请求 -->
          <button
            v-else
            type="button"
            class="group inline-flex items-center gap-1.5 rounded text-left text-sm focus-visible:outline focus-visible:outline-primary-500"
            :aria-label="t('usage.tokenDetails')"
            :aria-expanded="detail?.kind === 'tokens' && detail.row === row"
            @mouseenter="!mobile && openDetail($event, row, 'tokens')"
            @mouseleave="scheduleClose"
            @keydown.tab="closeDetail"
            @click="openDetail($event, row, 'tokens')"
          >
            <span class="block max-w-48 space-y-1 text-sm tabular-nums">
              <span class="flex items-center gap-2">
                <span class="inline-flex items-center gap-1">
                  <Icon name="arrowDown" size="sm" class="h-3.5 w-3.5 text-emerald-500" />
                  <span class="font-medium text-gray-900 dark:text-white">{{ row.input_tokens?.toLocaleString() || 0 }}</span>
                </span>
                <span class="inline-flex items-center gap-1">
                  <Icon name="arrowUp" size="sm" class="h-3.5 w-3.5 text-violet-500" />
                  <span class="font-medium text-gray-900 dark:text-white">{{ row.output_tokens?.toLocaleString() || 0 }}</span>
                </span>
              </span>
              <span v-if="row.cache_read_tokens > 0 || row.cache_creation_tokens > 0" class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span v-if="row.cache_read_tokens > 0" class="inline-flex items-center gap-1" :title="row.cache_read_tokens.toLocaleString()">
                  <span class="text-xs text-sky-600 dark:text-sky-400">{{ t('usage.cacheRead') }}</span>
                  <span class="font-medium text-sky-600 dark:text-sky-400">{{ formatCacheTokens(row.cache_read_tokens) }}</span>
                </span>
                <span v-if="row.cache_creation_tokens > 0" class="inline-flex items-center gap-1" :title="row.cache_creation_tokens.toLocaleString()">
                  <span class="text-xs text-amber-600 dark:text-amber-400">{{ t('usage.cacheWrite') }}</span>
                  <span class="font-medium text-amber-600 dark:text-amber-400">{{ formatCacheTokens(row.cache_creation_tokens) }}</span>
                  <span v-if="row.cache_creation_1h_tokens > 0" class="inline-flex items-center rounded px-1 py-px text-[10px] font-medium leading-tight bg-orange-100 text-orange-600 ring-1 ring-inset ring-orange-200 dark:bg-orange-500/20 dark:text-orange-400 dark:ring-orange-500/30">1h</span>
                  <span v-if="(row.cache_creation_12h_tokens ?? 0) > 0" class="inline-flex items-center rounded px-1 py-px text-[10px] font-medium leading-tight bg-orange-100 text-orange-600 ring-1 ring-inset ring-orange-200 dark:bg-orange-500/20 dark:text-orange-400 dark:ring-orange-500/30">12h</span>
                  <span v-if="row.cache_ttl_overridden" :title="t('usage.cacheTtlOverriddenHint')" class="inline-flex items-center rounded px-1 py-px text-[10px] font-medium leading-tight bg-rose-100 text-rose-600 ring-1 ring-inset ring-rose-200 dark:bg-rose-500/20 dark:text-rose-400 dark:ring-rose-500/30 cursor-help">R</span>
                </span>
              </span>
              <span v-if="hasImageInputTokens(row)" class="flex items-center gap-2">
                <span class="inline-flex items-center gap-1">
                  <svg class="h-3.5 w-3.5 text-fuchsia-500" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z" /></svg>
                  <span class="font-medium text-fuchsia-600 dark:text-fuchsia-400">{{ row.image_input_tokens.toLocaleString() }}</span>
                </span>
              </span>
              <span v-if="hasImageOutputTokens(row)" class="flex items-center gap-2">
                <span class="inline-flex items-center gap-1">
                  <svg class="h-3.5 w-3.5 text-pink-500" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z" /></svg>
                  <span class="font-medium text-pink-600 dark:text-pink-400">{{ row.image_output_tokens.toLocaleString() }}</span>
                </span>
              </span>
            </span>
            <Icon name="infoCircle" size="xs" class="shrink-0 text-gray-400 group-hover:text-blue-500 dark:group-hover:text-blue-400" />
          </button>
        </template>

        <template #cell-cost="{ row }">
          <button
            type="button"
            class="group rounded text-left text-sm tabular-nums focus-visible:outline focus-visible:outline-primary-500"
            :aria-label="t('usage.costDetails')"
            :aria-expanded="detail?.kind === 'cost' && detail.row === row"
            @mouseenter="!mobile && openDetail($event, row, 'cost')"
            @mouseleave="scheduleClose"
            @keydown.tab="closeDetail"
            @click="openDetail($event, row, 'cost')"
          >
            <span class="flex items-center gap-1.5">
              <span class="font-medium text-green-600 dark:text-green-400">${{ row.actual_cost?.toFixed(6) || '0.000000' }}</span>
              <span
                v-if="row.long_context_billing_applied"
                data-testid="long-context-billing-marker"
                :title="t('admin.usage.longContextPricingTooltip')"
                class="inline-flex items-center rounded px-1 py-px text-[10px] font-semibold leading-tight bg-amber-100 text-amber-700 ring-1 ring-inset ring-amber-200 dark:bg-amber-500/20 dark:text-amber-300 dark:ring-amber-500/30"
              >{{ t('admin.usage.longContext') }}</span>
              <Icon name="infoCircle" size="xs" class="shrink-0 text-gray-400 group-hover:text-blue-500 dark:group-hover:text-blue-400" />
            </span>
            <span v-if="showAccountBilling && row.account_rate_multiplier != null" class="mt-0.5 block text-[11px] text-orange-500 dark:text-orange-400">
              A ${{ accountBilled(row).toFixed(6) }}
            </span>
          </button>
        </template>

        <template #cell-latency="{ row }">
          <UsageLatencyCell :row="row" :exclude-first-token-time="excludeFirstTokenTime" />
        </template>

        <template #cell-created_at="{ value }">
          <span class="text-sm text-gray-600 dark:text-gray-400">{{ formatDateTime(value) }}</span>
        </template>

        <template #cell-request_id="{ row }">
          <div v-if="row.request_id" class="flex max-w-[160px] items-center gap-1.5">
            <span class="truncate font-mono text-xs text-gray-500 dark:text-gray-400" :title="row.request_id">
              {{ row.request_id }}
            </span>
            <button
              type="button"
              class="shrink-0 rounded p-0.5 text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-dark-700 dark:hover:text-gray-300"
              :class="copiedRequestId === row.request_id ? 'text-green-500 hover:text-green-500' : ''"
              :title="copiedRequestId === row.request_id ? t('keys.copied') : t('keys.copyToClipboard')"
              @click="copyRequestId(row.request_id)"
            >
              <Icon :name="copiedRequestId === row.request_id ? 'check' : 'copy'" size="sm" class="h-3.5 w-3.5" />
            </button>
          </div>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-upstream_request_id="{ row }">
          <div v-if="row.upstream_request_id" class="flex max-w-[160px] items-center gap-1.5">
            <span class="truncate font-mono text-xs text-gray-500 dark:text-gray-400" :title="row.upstream_request_id">
              {{ row.upstream_request_id }}
            </span>
            <button
              type="button"
              class="shrink-0 rounded p-0.5 text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-dark-700 dark:hover:text-gray-300"
              :class="copiedRequestId === row.upstream_request_id ? 'text-green-500 hover:text-green-500' : ''"
              :title="copiedRequestId === row.upstream_request_id ? t('keys.copied') : t('keys.copyToClipboard')"
              @click="copyUpstreamRequestId(row.upstream_request_id)"
            >
              <Icon :name="copiedRequestId === row.upstream_request_id ? 'check' : 'copy'" size="sm" class="h-3.5 w-3.5" />
            </button>
          </div>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-user_agent="{ row }">
          <span v-if="row.user_agent" class="text-sm text-gray-600 dark:text-gray-400 block max-w-[320px] truncate" :title="row.user_agent">{{ formatUserAgent(row.user_agent) }}</span>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #cell-ip_address="{ row }">
          <div v-if="row.ip_address">
            <span class="text-sm font-mono text-gray-600 dark:text-gray-400">{{ row.ip_address }}</span>
            <IpGeoCell :ip="row.ip_address" />
          </div>
          <span v-else class="text-sm text-gray-400 dark:text-gray-500">-</span>
        </template>

        <template #empty><EmptyState :message="t('usage.noRecords')" /></template>
      </DataTable>
    </div>
  </div>

  <UsageDetailPopover
    :anchor="detail?.anchor ?? null"
    :mobile="mobile"
    :title="detailTitle"
    @close="closeDetail"
    @enter="cancelClose"
    @leave="scheduleClose"
  >
    <div v-if="detail" class="rounded-lg border border-gray-700 bg-gray-900 px-3 py-2.5 text-xs tabular-nums text-white dark:border-gray-600 dark:bg-gray-800">
      <div v-if="!mobile" class="mb-1 font-semibold text-gray-300">{{ detailTitle }}</div>
      <div v-if="tokenTooltipData" class="space-y-1.5">
        <div class="space-y-1">
          <div v-if="!hasImageInputTokens(tokenTooltipData)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.inputTokens') }}</span>
            <span class="font-medium text-white">{{ (tokenTooltipData.input_tokens ?? 0).toLocaleString() }}</span>
          </div>
          <div v-if="hasImageInputTokens(tokenTooltipData) && textInputTokens(tokenTooltipData) > 0" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.inputTokens') }}</span>
            <span class="font-medium text-white">{{ textInputTokens(tokenTooltipData).toLocaleString() }}</span>
          </div>
          <div v-if="hasImageInputTokens(tokenTooltipData)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('usage.imageInputTokens') }}</span>
            <span class="font-medium text-fuchsia-300">{{ tokenTooltipData.image_input_tokens.toLocaleString() }}</span>
          </div>
          <div v-if="tokenTooltipData.output_tokens > 0 && !hasImageOutputTokens(tokenTooltipData)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.outputTokens') }}</span>
            <span class="font-medium text-white">{{ tokenTooltipData.output_tokens.toLocaleString() }}</span>
          </div>
          <div v-if="hasImageOutputTokens(tokenTooltipData) && textOutputTokens(tokenTooltipData) > 0" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.outputTokens') }}</span>
            <span class="font-medium text-white">{{ textOutputTokens(tokenTooltipData).toLocaleString() }}</span>
          </div>
          <div v-if="hasImageOutputTokens(tokenTooltipData)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('usage.imageOutputTokens') }}</span>
            <span class="font-medium text-pink-300">{{ tokenTooltipData.image_output_tokens.toLocaleString() }}</span>
          </div>
          <div class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.cacheCreationTokens') }}</span>
            <span class="font-medium text-amber-300">{{ cacheCreationValue(tokenTooltipData).toLocaleString('zh-CN') }}</span>
          </div>
          <div v-for="bucket in cacheWrites" :key="bucket.ttl" class="flex items-center justify-between gap-4 pl-3">
            <span class="text-gray-400">{{ bucket.ttl }}</span>
            <span>{{ bucket.tokens.toLocaleString() }}</span>
          </div>
          <div v-if="tokenTooltipData.cache_ttl_overridden" class="flex items-center justify-between gap-4">
            <span class="text-gray-400 flex items-center gap-1.5">
              {{ t('usage.cacheTtlOverriddenLabel') }}
              <span class="inline-flex items-center rounded px-1 py-px text-[10px] font-medium leading-tight bg-rose-500/20 text-rose-400 ring-1 ring-inset ring-rose-500/30">R-{{ tokenTooltipData.cache_creation_1h_tokens > 0 ? '5m' : '1H' }}</span>
            </span>
            <span class="font-medium text-rose-400">{{ tokenTooltipData.cache_creation_1h_tokens > 0 ? t('usage.cacheTtlOverridden1h') : t('usage.cacheTtlOverridden5m') }}</span>
          </div>
          <div class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.cacheReadTokens') }}</span>
            <span class="font-medium text-sky-300">{{ (tokenTooltipData.cache_read_tokens ?? 0).toLocaleString() }}</span>
          </div>
          <div class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('usage.cacheHitRate') }}</span>
            <span class="font-medium text-emerald-400">{{ formatUsageCacheRate(tokenTooltipData) ?? '-' }}</span>
          </div>
        </div>
        <div class="flex items-center justify-between gap-6 border-t border-gray-700 pt-1.5">
          <span class="text-gray-400">{{ t('usage.totalTokens') }}</span>
          <span class="font-semibold text-blue-400">{{ ((tokenTooltipData.input_tokens || 0) + (tokenTooltipData.output_tokens || 0) + (tokenTooltipData.cache_creation_tokens || 0) + (tokenTooltipData.cache_read_tokens || 0)).toLocaleString() }}</span>
        </div>
      </div>
      <div v-else-if="costTooltipData" class="space-y-1.5">
        <!-- Cost Breakdown -->
        <div class="mb-2 border-b border-gray-700 pb-1.5">
          <div v-if="costTooltipData.input_cost > 0" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.inputCost') }}</span>
            <span class="font-medium text-white">${{ costTooltipData.input_cost.toFixed(8) }}</span>
          </div>
          <div v-if="hasImageInputCost(costTooltipData)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('usage.imageInputCost') }}</span>
            <span class="font-medium text-fuchsia-300">${{ costTooltipData.image_input_cost.toFixed(8) }}</span>
          </div>
          <div v-if="costTooltipData.output_cost > 0" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.outputCost') }}</span>
            <span class="font-medium text-white">${{ costTooltipData.output_cost.toFixed(8) }}</span>
          </div>
          <div v-if="hasImageOutputCost(costTooltipData)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('usage.imageOutputCost') }}</span>
            <span class="font-medium text-pink-300">${{ costTooltipData.image_output_cost.toFixed(8) }}</span>
          </div>
          <!-- Token billing: show unit prices per 1M tokens -->
          <template v-if="!isImageUsage(costTooltipData) && (!costTooltipData.billing_mode || costTooltipData.billing_mode === BILLING_MODE_TOKEN)">
            <div v-if="textInputTokens(costTooltipData) > 0" class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.inputTokenPrice') }}</span>
              <span class="font-medium text-sky-300">{{ formatTokenPricePerMillion(costTooltipData.input_cost, textInputTokens(costTooltipData)) }} {{ t('usage.perMillionTokens') }}</span>
            </div>
            <div v-if="hasImageInputTokens(costTooltipData)" class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageInputTokenPrice') }}</span>
              <span class="font-medium text-fuchsia-300">{{ formatTokenPricePerMillion(costTooltipData.image_input_cost ?? 0, costTooltipData.image_input_tokens) }} {{ t('usage.perMillionTokens') }}</span>
            </div>
            <div v-if="costTooltipData.output_cost > 0 && textOutputTokens(costTooltipData) > 0" class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.outputTokenPrice') }}</span>
              <span class="font-medium text-violet-300">{{ formatTokenPricePerMillion(costTooltipData.output_cost, textOutputTokens(costTooltipData)) }} {{ t('usage.perMillionTokens') }}</span>
            </div>
            <div v-if="hasImageOutputTokens(costTooltipData)" class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageOutputTokenPrice') }}</span>
              <span class="font-medium text-pink-300">{{ formatTokenPricePerMillion(costTooltipData.image_output_cost ?? 0, costTooltipData.image_output_tokens) }} {{ t('usage.perMillionTokens') }}</span>
            </div>
            <div v-if="costTooltipData.cache_read_tokens > 0" class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.cacheReadTokenPrice') }}</span>
              <span class="font-medium text-sky-300">{{ formatTokenPricePerMillion(costTooltipData.cache_read_cost, costTooltipData.cache_read_tokens) }} {{ t('usage.perMillionTokens') }}</span>
            </div>
            <div v-if="costTooltipData.cache_creation_tokens > 0" class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.cacheWriteTokenPrice') }}</span>
              <span class="font-medium text-amber-300">{{ formatTokenPricePerMillion(costTooltipData.cache_creation_cost, costTooltipData.cache_creation_tokens) }} {{ t('usage.perMillionTokens') }}</span>
            </div>
          </template>
          <template v-else-if="isImageUsage(costTooltipData)">
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageCount') }}</span>
              <span class="font-medium text-white">{{ costTooltipData.image_count }}{{ t('usage.imageUnit') }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageBillingSize') }}</span>
              <span class="font-medium text-white">{{ formatImageBillingSize(costTooltipData, t) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageSizeSource') }}</span>
              <span class="font-medium text-white">{{ formatImageSizeSource(costTooltipData, t) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageInputSize') }}</span>
              <span class="font-medium text-white">{{ formatImageInputSize(costTooltipData, t) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageOutputSize') }}</span>
              <span class="font-medium text-white">{{ formatImageOutputSize(costTooltipData, t) }}</span>
            </div>
            <div v-if="formatImageSizeBreakdown(costTooltipData)" class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageSizeBreakdown') }}</span>
              <span class="font-medium text-white">{{ formatImageSizeBreakdown(costTooltipData) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageUnitPrice') }}</span>
              <span class="font-medium text-sky-300">${{ imageUnitPrice(costTooltipData).toFixed(8) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-400">{{ t('usage.imageTotalPrice') }}</span>
              <span class="font-medium text-white">${{ costTooltipData.total_cost?.toFixed(8) || '0.00000000' }}</span>
            </div>
          </template>
          <div v-else class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('usage.unitPrice') }}</span>
            <span class="font-medium text-sky-300">${{ costTooltipData.total_cost?.toFixed(8) || '0.00000000' }}</span>
          </div>
          <div v-if="costTooltipData.cache_creation_cost > 0 || (costTooltipData.cache_creation_tokens > 0 && costTooltipData.cache_creation_cost != null)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.cacheCreationCost') }}</span>
            <span class="font-medium text-white">${{ costTooltipData.cache_creation_cost.toFixed(8) }}</span>
          </div>
          <div v-if="costTooltipData.cache_read_cost > 0 || (costTooltipData.cache_read_tokens > 0 && costTooltipData.cache_read_cost != null)" class="flex items-center justify-between gap-4">
            <span class="text-gray-400">{{ t('admin.usage.cacheReadCost') }}</span>
            <span class="font-medium text-white">${{ costTooltipData.cache_read_cost.toFixed(8) }}</span>
          </div>
        </div>
        <!-- Rate and Summary -->
        <div class="flex items-center justify-between gap-6">
          <span class="text-gray-400">{{ t('usage.serviceTier') }}</span>
          <span class="font-semibold text-cyan-300">{{ getUsageServiceTierLabel(costTooltipData.service_tier, t) }}</span>
        </div>
        <div class="flex items-center justify-between gap-6">
          <span class="text-gray-400">{{ t('usage.rate') }}</span>
          <span class="font-semibold text-blue-400">{{ formatMultiplier(costTooltipData.rate_multiplier ?? 1) }}x</span>
        </div>
        <div class="flex items-center justify-between gap-6">
          <span class="text-gray-400">{{ t('usage.original') }}</span>
          <span class="font-medium text-white">${{ costTooltipData.total_cost?.toFixed(8) || '0.00000000' }}</span>
        </div>
        <div class="flex items-center justify-between gap-6">
          <span class="text-gray-400">{{ t('usage.userBilled') }}</span>
          <span class="font-semibold text-green-400">${{ costTooltipData.actual_cost?.toFixed(8) || '0.00000000' }}</span>
        </div>
        <!-- Account billing (separated from user billing) -->
        <template v-if="showAccountBilling">
          <div class="flex items-center justify-between gap-6 border-t border-gray-700 pt-1.5">
            <span class="text-gray-400">{{ t('usage.accountMultiplier') }}</span>
            <span class="font-semibold text-blue-400">{{ formatMultiplier(costTooltipData.account_rate_multiplier ?? 1) }}x</span>
          </div>
          <div class="flex items-center justify-between gap-6">
            <span class="text-gray-400">{{ t('usage.accountBilled') }}</span>
            <span class="font-semibold text-green-400">${{ accountBilled(costTooltipData).toFixed(8) }}</span>
          </div>
        </template>
      </div>
    </div>
  </UsageDetailPopover>
</template>

<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useTimeoutFn, useWindowSize } from '@vueuse/core'
import { t } from '@/messages'
import { cacheCreationValue } from '@/utils/cacheCreation'
import { useAppStore } from '@/stores/app'
import { formatDateTime, formatReasoningEffort, reasoningEffortValuesEqual } from '@/utils/format'
import { formatUsageCacheRate } from '@/utils/usageCacheRate'
import { formatCacheTokens, formatMultiplier } from '@/utils/formatters'
import { formatTokenPricePerMillion } from '@/utils/usagePricing'
import { getUsageServiceTierLabel } from '@/utils/usageServiceTier'
import { resolveUsageRequestType } from '@/utils/usageRequestType'
import UsageLatencyCell from './UsageLatencyCell.vue'
import UsageDetailPopover from './UsageDetailPopover.vue'
import {
  BILLING_MODE_TOKEN,
  getBillingModeLabel,
  getBillingModeBadgeClass,
  isImageUsage,
  getDisplayBillingMode,
  imageUnitPrice,
} from '@/utils/billingMode'
import {
  formatImageBillingSize,
  formatImageInputSize,
  formatImageOutputSize,
  formatImageSizeBreakdown,
  formatImageSizeSource,
  hasImageOutputTokens,
  textOutputTokens,
  hasImageOutputCost,
  hasImageInputTokens,
  textInputTokens,
  hasImageInputCost,
} from '@/utils/imageUsage'

/** Compute the account-billed cost for display: (account_stats_cost ?? total_cost) * rate_multiplier */
function accountBilled(row: { total_cost?: number | null; account_stats_cost?: number | null; account_rate_multiplier?: number | null }): number {
  const base = row.account_stats_cost != null ? row.account_stats_cost : (row.total_cost ?? 0)
  const result = base * (row.account_rate_multiplier ?? 1)
  return Number.isNaN(result) ? 0 : result
}


import DataTable from '@/components/common/DataTable.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import IpGeoCell from '@/components/common/IpGeoCell.vue'
import Icon from '@/components/icons/Icon.vue'
import { fetchBatch, getEntry } from '@/utils/ipGeoLookup'
import type { AdminUsageLog } from '@/types'
import type { Column } from '@/components/common/types'

interface Props {
  data: AdminUsageLog[]
  loading?: boolean
  columns: Column[]
  excludeFirstTokenTime?: boolean
  serverSideSort?: boolean
  defaultSortKey?: string
  defaultSortOrder?: 'asc' | 'desc'
  showAccountBilling?: boolean
  showUpstreamEndpoint?: boolean
  /** 嵌入统一卡片内使用：去掉自身卡片外观 */
  flat?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  loading: false,
  serverSideSort: false,
  defaultSortKey: '',
  defaultSortOrder: 'asc',
  showAccountBilling: true,
  showUpstreamEndpoint: true,
  flat: false
})
const emit = defineEmits<{
  userClick: [userID: number, email?: string]
  sort: [key: string, order: 'asc' | 'desc']
  ipGeoBatchFailed: []
}>()
const appStore = useAppStore()
const copiedRequestId = ref<string | null>(null)
const showAccountBilling = props.showAccountBilling
const showUpstreamEndpoint = props.showUpstreamEndpoint
const ipGeoBatchLoading = ref(false)

const showIpGeoToolbar = computed(() => props.columns.some((col) => col.key === 'ip_address'))

const { width } = useWindowSize()
const mobile = computed(() => width.value < 768)
// 笔记本宽度下先展示用量、费用和缓存率，宽屏和手机卡片沿用完整列顺序。
const compact = computed(() => !mobile.value && width.value < 1700)
const primaryColumns = new Set(['api_key', 'account', 'model', 'reasoning_effort', 'tokens', 'cost', 'latency'])
const tableColumns = computed(() => {
  if (!compact.value) return props.columns
  return [
    ...props.columns.filter(column => primaryColumns.has(column.key)),
    ...props.columns.filter(column => !primaryColumns.has(column.key)),
  ]
})

const hasReasoningEffortMapping = (row: AdminUsageLog): boolean => {
  const requested = row.reasoning_effort?.trim() || ''
  const forwarded = row.upstream_reasoning_effort?.trim() || ''
  return requested !== '' && forwarded !== '' && !reasoningEffortValuesEqual(requested, forwarded)
}

const sentUpstreamModel = (row: AdminUsageLog): string => row.upstream_model?.trim() || row.model?.trim() || ''

const normalizeModelVariant = (model: string): string => model
  .trim()
  .toLowerCase()
  .replace(/-latest$/, '')
  .replace(/-\d{4}-\d{2}-\d{2}$/, '')
  .replace(/-\d{8}$/, '')

const GEMINI_THINKING_TIER_SUFFIX = /-(minimal|low|medium|high|xhigh|max|tiered)$/

const normalizeAuditModelName = (model: string): string => model.trim().toLowerCase().replace(/^models\//, '')

// Antigravity reports the base Gemini model (gemini-4-neon) for tier IDs such as
// gemini-4-neon-high. The backend no longer flags this pair; this keeps rows recorded
// before that fix classified as a variant rather than a different model.
const isGeminiThinkingTierBaseResponse = (sent: string, response: string): boolean => {
  const sentName = normalizeAuditModelName(sent)
  if (!sentName.startsWith('gemini-') || !GEMINI_THINKING_TIER_SUFFIX.test(sentName)) return false
  const base = sentName.replace(GEMINI_THINKING_TIER_SUFFIX, '')
  return base !== 'gemini' && base === normalizeAuditModelName(response)
}

const isLikelyModelVariant = (row: AdminUsageLog): boolean => {
  const sent = sentUpstreamModel(row)
  const response = row.upstream_response_model?.trim() || ''
  if (sent === '' || response === '') return false
  return normalizeModelVariant(sent) === normalizeModelVariant(response) ||
    isGeminiThinkingTierBaseResponse(sent, response)
}

const modelAuditTitle = (row: AdminUsageLog): string => [
  `${t('usage.requestedModel')}: ${row.model || '-'}`,
  `${t('usage.sentUpstreamModel')}: ${sentUpstreamModel(row) || '-'}`,
  `${t('usage.upstreamResponseModel')}: ${row.upstream_response_model || '-'}`,
].join('\n')

const currentPageIps = computed(() =>
  Array.from(new Set(props.data.map((row) => row.ip_address).filter((ip): ip is string => Boolean(ip))))
)

const pendingIpCount = computed(() => {
  if (!showIpGeoToolbar.value) return 0
  return currentPageIps.value.filter((ip) => {
    const status = getEntry(ip).status
    return status === 'idle' || status === 'error'
  }).length
})

const handleBatchFetchIpGeo = async () => {
  ipGeoBatchLoading.value = true
  try {
    const ok = await fetchBatch(currentPageIps.value)
    if (!ok) emit('ipGeoBatchFailed')
  } finally {
    ipGeoBatchLoading.value = false
  }
}

const copyIdentifier = async (value: string, copiedMessage: string) => {
  try {
    await navigator.clipboard.writeText(value)
    copiedRequestId.value = value
    appStore.showSuccess(copiedMessage)
    window.setTimeout(() => {
      if (copiedRequestId.value === value) copiedRequestId.value = null
    }, 2000)
  } catch {
    appStore.showError(t('common.copyFailed'))
  }
}

const copyRequestId = (requestId: string) => copyIdentifier(requestId, t('admin.usage.requestIdCopied'))
const copyUpstreamRequestId = (upstreamRequestId: string) =>
  copyIdentifier(upstreamRequestId, t('admin.usage.upstreamRequestIdCopied'))

type DetailKind = 'tokens' | 'cost'
const detail = shallowRef<{ kind: DetailKind; row: AdminUsageLog; anchor: HTMLElement } | null>(null)
const detailTitle = computed(() => detail.value?.kind === 'tokens' ? t('usage.tokenDetails') : t('usage.costDetails'))
const tokenTooltipData = computed(() => detail.value?.kind === 'tokens' ? detail.value.row : null)
const costTooltipData = computed(() => detail.value?.kind === 'cost' ? detail.value.row : null)
const cacheWrites = computed(() => {
  const row = tokenTooltipData.value
  if (!row) return []
  return [
    { ttl: '5m', tokens: row.cache_creation_5m_tokens },
    { ttl: '30m', tokens: row.cache_creation_30m_tokens ?? 0 },
    { ttl: '1h', tokens: row.cache_creation_1h_tokens },
    { ttl: '12h', tokens: row.cache_creation_12h_tokens ?? 0 },
  ].filter(bucket => bucket.tokens > 0)
})

// 留出鼠标从单元格移入浮层的时间。
const { start: deferClose, stop: cancelClose } = useTimeoutFn(closeDetail, 120, { immediate: false })
function openDetail(event: Event, row: AdminUsageLog, kind: DetailKind) {
  cancelClose()
  detail.value = { kind, row, anchor: event.currentTarget as HTMLElement }
}
function scheduleClose() {
  if (!mobile.value) deferClose()
}
function closeDetail() {
  cancelClose()
  detail.value = null
}
watch([() => props.data, tableColumns, () => props.loading, mobile], closeDetail)

const getRequestTypeLabel = (row: AdminUsageLog): string => {
  const requestType = resolveUsageRequestType(row)
  if (requestType === 'cyber') return t('usage.cyber')
  if (requestType === 'live') return t('usage.live')
  if (requestType === 'ws_v2') return t('usage.ws')
  if (requestType === 'stream') return t('usage.stream')
  if (requestType === 'sync') return t('usage.sync')
  return t('usage.unknown')
}

const getRequestTypeBadgeClass = (row: AdminUsageLog): string => {
  const requestType = resolveUsageRequestType(row)
  if (requestType === 'cyber') return 'bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200'
  if (requestType === 'live') return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900 dark:text-emerald-200'
  if (requestType === 'ws_v2') return 'bg-violet-100 text-violet-800 dark:bg-violet-900 dark:text-violet-200'
  if (requestType === 'stream') return 'bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200'
  if (requestType === 'sync') return 'bg-gray-100 text-gray-800 dark:bg-gray-700 dark:text-gray-200'
  return 'bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200'
}

const formatUserAgent = (ua: string): string => {
  return ua
}

</script>
