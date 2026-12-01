<script setup lang="ts">
import { ref } from 'vue'
import { api, ApiError, errorText } from '../lib/api'

type CooldownSettings = { days: number; version: number }

const path = '/implementations/cooldown-settings'
const dialog = ref<HTMLDialogElement>()
const days = ref<number | string>('')
const version = ref(0)
const busy = ref(false)
const stale = ref(false)
const error = ref('')
const notice = ref('')

/**
 * 用途 读取冷却天数和当前配置版本。
 * 参数 无。
 * 返回值 配置读取任务及错误反馈。
 */
async function load() {
  busy.value = true
  error.value = ''
  version.value = 0
  try {
    const result = await api<CooldownSettings>(path)
    days.value = result.days
    version.value = result.version
    stale.value = false
  } catch (failure) {
    error.value = errorText(failure)
  } finally {
    busy.value = false
  }
}

/**
 * 用途 打开设置弹窗并获取当前配置。
 * 参数 无。
 * 返回值 配置读取任务。
 */
function open() {
  notice.value = ''
  dialog.value?.showModal()
  return load()
}

/**
 * 用途 保存监管端的冷却期限，检测配置是否已被其他人修改。
 * 参数 无，读取弹窗中的天数及版本。
 * 返回值 保存任务及办理反馈。
 */
async function save() {
  const value = days.value
  if (busy.value || stale.value || !version.value) return
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 1 || value > 365) {
    error.value = '请输入 1 至 365 之间的整数天数。'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const result = await api<CooldownSettings>(path, {
      method: 'PUT', body: { days: value, expectedVersion: version.value },
    })
    notice.value = '已保存审批冷却期限 ' + result.days + ' 天。'
    dialog.value?.close()
  } catch (failure) {
    stale.value = failure instanceof ApiError && failure.status === 409
    error.value = errorText(failure)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <button type="button" class="button neutral" @click="open">冷却期限配置</button>
  <span v-if="notice" class="muted" role="status">{{ notice }}</span>
  <Teleport to="body">
    <dialog ref="dialog" class="decision-dialog" aria-labelledby="implementation-cooldown-heading"
      @cancel.prevent="!busy && dialog?.close()">
      <form @submit.prevent="save">
        <h2 id="implementation-cooldown-heading">实施报备审批冷却期限</h2>
        <p>机构同一报备第二次及之后被人工退回时，按此天数计算新的冷却截止时间。</p>
        <label class="field">
          <span>冷却天数</span>
          <input v-model.number="days" type="number" min="1" max="365" step="1"
            required :disabled="busy || !version || stale">
        </label>
        <p v-if="error" class="form-message error-message" role="alert">{{ error }}</p>
        <div class="form-actions">
          <button type="button" class="button neutral" :disabled="busy" @click="dialog?.close()">取消</button>
          <button v-if="error && (stale || !version)" type="button" class="button neutral"
            :disabled="busy" @click="load">重新读取配置</button>
          <button type="submit" class="button primary" :disabled="busy || stale || !version">保存</button>
        </div>
      </form>
    </dialog>
  </Teleport>
</template>
