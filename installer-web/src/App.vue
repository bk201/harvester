<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { confirmStep, Store } from './store'
import AppShell from './components/AppShell.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import InstallProgress from './components/InstallProgress.vue'
import ReadOnlyBanner from './components/ReadOnlyBanner.vue'
import SignIn from './components/SignIn.vue'
import StepForm from './components/StepForm.vue'
import SummaryView from './components/SummaryView.vue'
import WarningsBox from './components/WarningsBox.vue'

const props = defineProps<{ store?: Store }>()
const store = props.store ?? new Store()
const s = store.state

// The page that applies the management network, which can change the
// address of this page.
const networkStep = 'network'

const dialog = ref<'' | 'install' | 'network'>('')

const step = computed(() => s.wizard?.steps[s.stepIndex])
const pages = computed(() => {
  const steps = s.wizard?.steps ?? []
  const items = steps.map((p, i) => ({
    name: p.name || p.title,
    state: (s.screen === 'install' || i < s.stepIndex ? 'done' : i === s.stepIndex ? 'current' : 'pending') as
      | 'done'
      | 'current'
      | 'pending',
  }))
  if (items.length) {
    items.push({ name: 'Install', state: s.screen === 'install' ? 'current' : 'pending' })
  }
  return items
})
const nextLabel = computed(() => {
  if (step.value?.id === confirmStep) return 'Install'
  if (step.value?.warnings?.length) return 'Proceed anyway'
  return s.stepIndex === (s.wizard?.steps.length ?? 0) - 1 ? 'Continue' : 'Next'
})
const vip = computed(() => {
  const summary = s.wizard?.steps.find((p) => p.id === confirmStep)?.summary ?? []
  const item = summary.flatMap((sec) => sec.items ?? []).find((i) => i.label === 'VIP')
  return item?.value.replace(/\s*\(DHCP\)$/, '')
})
const newAddress = computed(() => (s.values.method === 'static' ? (s.values.address ?? '').split('/')[0] : ''))

function next() {
  if (step.value?.id === confirmStep) {
    dialog.value = 'install'
  } else if (step.value?.id === networkStep) {
    dialog.value = 'network'
  } else {
    void store.submit()
  }
}

function confirmed() {
  dialog.value = ''
  void store.submit()
}

onMounted(() => void store.start())
onUnmounted(() => store.stop())
</script>

<template>
  <AppShell :version="s.system?.version" :pages="pages">
    <template v-if="s.controller" #banner>
      <ReadOnlyBanner :controller="s.controller" @take="store.takeControl()" />
    </template>

    <SignIn v-if="s.screen === 'signin'" :error="s.error" @submit="(code) => store.signIn(code)" />

    <p v-else-if="s.screen === 'loading'" class="status">Connecting to the installer...</p>

    <p v-else-if="s.screen === 'unavailable'" class="status error">
      The installer is not available. It stops when the installation reboots the machine.
    </p>

    <InstallProgress
      v-else-if="s.screen === 'install' && s.install"
      :install="s.install"
      :logs="s.logs"
      :vip="vip"
      @cancel-reboot="store.cancelReboot()"
    />

    <form v-else-if="step" class="page" @submit.prevent="next">
      <h2>{{ step.title }}</h2>
      <WarningsBox v-if="step.warnings?.length" :warnings="step.warnings" />
      <SummaryView v-if="step.summary?.length" :sections="step.summary" />
      <StepForm
        :step="step"
        :values="s.values"
        :errors="s.errors"
        :disabled="!!s.controller || !!s.busy"
        @change="(id, v) => store.setValue(id, v)"
      />
      <p v-if="step.note" class="note">{{ step.note }}</p>
      <p v-if="s.errors['']" class="error" role="alert">{{ s.errors[''] }}</p>
      <!-- Enter in a field submits the page. -->
      <button type="submit" hidden />
    </form>

    <template v-if="s.screen === 'wizard'" #actions>
      <span v-if="s.busy" class="busy" role="status">{{ s.busy }}</span>
      <button type="button" :disabled="s.stepIndex === 0 || !!s.busy || !!s.controller" @click="store.back()">Back</button>
      <button type="button" class="primary" :disabled="!!s.busy || !!s.controller" @click="next">{{ nextLabel }}</button>
    </template>
  </AppShell>

  <ConfirmDialog v-if="dialog === 'install'" title="Install Harvester?" confirm="Install" @confirm="confirmed" @cancel="dialog = ''">
    {{ step?.note || 'Harvester will be installed with these settings.' }}
  </ConfirmDialog>

  <ConfirmDialog v-if="dialog === 'network'" title="Apply the network?" confirm="Apply" @confirm="confirmed" @cancel="dialog = ''">
    <p>Applying the network can change the address of this machine, and this page then stops responding.</p>
    <p v-if="newAddress">
      Open <strong>https://{{ newAddress }}</strong> and sign in again with the same code.
    </p>
    <p v-else>The new address comes from DHCP: read it on the console, then open it and sign in again with the same code.</p>
  </ConfirmDialog>
</template>
