<template>
  <div class="space-y-3">
    <div>
      <label class="input-label">{{ t('checkin.groupModeLabel') }}</label>
      <Select
        :model-value="mode"
        :options="modeOptions"
        @update:model-value="handleModeChange"
      />
      <p class="input-hint">{{ t('checkin.groupModeHint') }}</p>
    </div>

    <div v-if="mode === 'whitelist'" class="space-y-3">
      <div>
        <label class="input-label">{{ t('checkin.groupWhitelistLabel') }}</label>
        <p class="input-hint mb-2">{{ t('checkin.groupWhitelistHint') }}</p>
        <div class="relative">
          <input
            v-model="search"
            type="text"
            class="input"
            :placeholder="t('checkin.groupWhitelistSearchPlaceholder')"
            @input="handleSearchInput"
          />
          <div
            v-if="search.trim()"
            class="absolute left-0 top-full z-30 mt-1 max-h-60 w-full overflow-y-auto rounded-lg border border-gray-200 bg-white py-1 shadow-lg dark:border-dark-600 dark:bg-dark-800"
          >
            <p v-if="searching" class="px-3 py-2 text-xs text-gray-500 dark:text-dark-400">
              {{ t('common.loading') }}
            </p>
            <p
              v-else-if="searchError"
              class="px-3 py-2 text-xs text-red-500"
            >
              {{ searchError }}
            </p>
            <p
              v-else-if="filteredResults.length === 0"
              class="px-3 py-2 text-xs text-gray-500 dark:text-dark-400"
            >
              {{ t('checkin.groupWhitelistSearchEmpty') }}
            </p>
            <button
              v-for="user in filteredResults"
              :key="user.id"
              type="button"
              class="flex w-full items-center justify-between px-3 py-2 text-left text-sm text-gray-700 hover:bg-gray-100 dark:text-dark-200 dark:hover:bg-dark-700"
              @click="addUser(user)"
            >
              <span class="truncate">{{ user.email }}</span>
              <span class="ml-2 flex-shrink-0 text-xs text-gray-400">
                #{{ user.id }}
              </span>
            </button>
          </div>
        </div>
      </div>

      <div class="rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-dark-700 dark:bg-dark-800/60">
        <p class="mb-2 text-xs font-medium text-gray-600 dark:text-dark-300">
          {{ t('checkin.groupWhitelistSelected', { count: userIds.length }) }}
        </p>
        <div v-if="userIds.length === 0" class="text-xs text-gray-400 dark:text-dark-500">
          {{ t('checkin.groupWhitelistSearchEmpty') }}
        </div>
        <div v-else class="flex flex-wrap gap-2">
          <span
            v-for="id in userIds"
            :key="id"
            class="inline-flex items-center gap-1 rounded-full bg-white px-2.5 py-1 text-xs text-gray-700 ring-1 ring-gray-200 dark:bg-dark-900 dark:text-dark-200 dark:ring-dark-600"
          >
            <span class="max-w-56 truncate">{{ userLabel(id) }}</span>
            <button
              type="button"
              class="text-gray-400 transition-colors hover:text-red-500"
              :title="t('checkin.groupWhitelistRemove')"
              @click="removeUser(id)"
            >
              <Icon name="x" size="xs" />
            </button>
          </span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AdminUser, CheckinBalanceMode } from '@/types'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{
  mode: CheckinBalanceMode
  userIds: number[]
}>()

const emit = defineEmits<{
  (e: 'update:mode', value: CheckinBalanceMode): void
  (e: 'update:userIds', value: number[]): void
}>()

const { t } = useI18n()
const search = ref('')
const searching = ref(false)
const searchError = ref('')
const results = ref<AdminUser[]>([])
const userCache = reactive<Record<number, AdminUser>>({})
let searchTimer: ReturnType<typeof setTimeout> | null = null
let searchSeq = 0

const modeOptions = computed<SelectOption[]>(() => [
  { value: 'off', label: t('checkin.groupModeOff') },
  { value: 'whitelist', label: t('checkin.groupModeWhitelist') },
  { value: 'all', label: t('checkin.groupModeAll') },
  { value: 'only', label: t('checkin.groupModeOnly') },
])

const filteredResults = computed(() =>
  results.value.filter((user) => !props.userIds.includes(user.id))
)

function handleModeChange(value: string | number | boolean | null | undefined) {
  const mode = String(value ?? 'off')
  if (mode !== 'off' && mode !== 'whitelist' && mode !== 'all' && mode !== 'only') return
  emit('update:mode', mode)
}

function userLabel(id: number): string {
  const user = userCache[id]
  return user ? `${user.email} (#${id})` : `#${id}`
}

function addUser(user: AdminUser) {
  userCache[user.id] = user
  if (!props.userIds.includes(user.id)) {
    emit('update:userIds', [...props.userIds, user.id])
  }
  search.value = ''
  results.value = []
}

function removeUser(id: number) {
  emit(
    'update:userIds',
    props.userIds.filter((item) => item !== id)
  )
}

function handleSearchInput() {
  searchError.value = ''
  if (searchTimer) clearTimeout(searchTimer)
  const keyword = search.value.trim()
  if (!keyword) {
    results.value = []
    searching.value = false
    return
  }
  searching.value = true
  searchTimer = setTimeout(async () => {
    const seq = ++searchSeq
    try {
      const response = await adminAPI.users.list(1, 15, { search: keyword })
      if (seq !== searchSeq) return
      results.value = response.items || []
      for (const user of results.value) {
        userCache[user.id] = user
      }
    } catch (error) {
      if (seq !== searchSeq) return
      results.value = []
      searchError.value = t('checkin.groupWhitelistSearchFailed')
      console.error('Failed to search users for checkin whitelist:', error)
    } finally {
      if (seq === searchSeq) searching.value = false
    }
  }, 250)
}

async function resolveSelectedUsers(ids: number[]) {
  const missing = ids.filter((id) => !userCache[id])
  if (missing.length === 0) return
  const results = await Promise.allSettled(
    missing.map((id) => adminAPI.users.getById(id))
  )
  results.forEach((result, index) => {
    if (result.status === 'fulfilled' && result.value) {
      userCache[missing[index]] = result.value
    }
  })
}

watch(
  () => props.userIds,
  (ids) => {
    void resolveSelectedUsers(ids)
  },
  { immediate: true, deep: true }
)

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})
</script>
