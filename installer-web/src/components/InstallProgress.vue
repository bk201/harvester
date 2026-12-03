<script setup lang="ts">
// The install: its stages and progress, and on request the output.
import { computed, nextTick, ref, watch } from 'vue'
import { InstallFailed, InstallSucceeded, type InstallStatus } from '../api/types.gen'

const props = defineProps<{ install: InstallStatus; logs: string[]; vip?: string }>()
const emit = defineEmits<{ cancelReboot: [] }>()

type LogView = 'hidden' | 'output' | 'full'
const view = ref<LogView>('hidden')
const logBox = ref<HTMLElement>()

const finished = computed(() => props.install.phase === InstallSucceeded || !!props.install.rebootPending)
const current = computed(() => Math.max(0, (props.install.stages ?? []).indexOf(props.install.stage ?? '')))
const title = computed(() => {
  if (props.install.phase === InstallFailed) return 'Installation failed'
  return finished.value ? 'Installation complete' : 'Installing Harvester'
})
const shown = computed(() => (view.value === 'output' ? props.logs.slice(-20) : props.logs))

function stageState(i: number): 'done' | 'current' | 'failed' | 'pending' {
  if (finished.value || i < current.value) return 'done'
  if (i === current.value) return props.install.phase === InstallFailed ? 'failed' : 'current'
  return 'pending'
}

function next() {
  view.value = view.value === 'hidden' ? 'output' : view.value === 'output' ? 'full' : 'hidden'
}

// Follow the end of the log.
watch(
  () => props.logs.length,
  async () => {
    await nextTick()
    logBox.value?.scrollTo({ top: logBox.value.scrollHeight })
  },
)
</script>

<template>
  <div class="install">
    <h2>{{ title }}</h2>
    <p v-if="install.phase === 'failed'" class="error" role="alert">{{ install.error }}</p>
    <p v-else-if="install.rebootCancelled" class="ok">The reboot was cancelled.</p>
    <p v-else-if="install.rebootPending" class="ok">
      The node is rebooting.
      <template v-if="vip">After it starts, Harvester is at <strong>https://{{ vip }}</strong>.</template>
    </p>

    <template v-if="view !== 'full'">
      <ol class="stages">
        <li v-for="(s, i) in install.stages ?? []" :key="s" :class="stageState(i)">{{ s }}</li>
      </ol>
      <div class="progress" role="progressbar" :aria-valuenow="install.progress" aria-valuemin="0" aria-valuemax="100">
        <div class="fill" :style="{ width: `${install.progress}%` }" />
        <span>{{ install.progress }}%</span>
      </div>
    </template>
    <pre v-if="view !== 'hidden'" ref="logBox" class="log" :class="view">{{ shown.join('\n') }}</pre>

    <div class="buttons">
      <button type="button" @click="next">
        {{ view === 'hidden' ? 'Show output' : view === 'output' ? 'Show full log' : 'Hide log' }}
      </button>
      <button v-if="install.rebootPending" type="button" class="primary" @click="emit('cancelReboot')">Cancel the reboot</button>
    </div>
  </div>
</template>
