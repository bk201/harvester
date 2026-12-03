<script setup lang="ts">
// The fields of a page, with their sections, and the help of the field the
// user is on.
import { computed, ref } from 'vue'
import type { WizardField, WizardStep } from '../api/types.gen'
import { widgetFor } from '../widgets'
import FieldInput from './FieldInput.vue'

const props = defineProps<{ step: WizardStep; values: Record<string, string>; errors: Record<string, string>; disabled?: boolean }>()
const emit = defineEmits<{ change: [id: string, value: string] }>()

// The field the user is on and, for lists, the option under the pointer.
const focused = ref('')
const hovered = ref(-1)

const fields = computed(() => props.step.fields ?? [])
const top = computed(() => fields.value.filter((f) => !f.under || !fields.value.some((p) => p.id === f.under)))
const childrenOf = (f: WizardField) => fields.value.filter((c) => c.under === f.id)

const help = computed(() => {
  const f = fields.value.find((x) => x.id === focused.value) ?? fields.value[0]
  if (!f) {
    return ''
  }
  const parts: string[] = []
  const options = f.options ?? []
  const widget = widgetFor(f)
  let option = hovered.value >= 0 ? options[hovered.value] : undefined
  if (!option && widget === 'list') {
    option = options.find((o) => o.value === props.values[f.id])
  }
  if (option?.description) {
    parts.push(option.description)
  }
  if (f.help) {
    parts.push(f.help)
  }
  return parts.join(' ')
})

function focus(id: string) {
  if (focused.value !== id) {
    focused.value = id
    hovered.value = -1
  }
}
</script>

<template>
  <div class="form">
    <template v-for="f in top" :key="f.id">
      <h3 v-if="f.section" class="section">{{ f.section }}</h3>
      <div @focusin="focus(f.id)" @mouseenter="focus(f.id)">
        <FieldInput
          :field="f"
          :value="values[f.id] ?? ''"
          :error="errors[f.id]"
          :disabled="disabled"
          @change="(v) => emit('change', f.id, v)"
          @option="(i) => { focus(f.id); hovered = i }"
        >
          <div v-for="c in childrenOf(f)" :key="c.id" @focusin.stop="focus(c.id)" @mouseenter.stop="focus(c.id)">
            <FieldInput
              :field="c"
              :value="values[c.id] ?? ''"
              :error="errors[c.id]"
              :disabled="disabled"
              @change="(v) => emit('change', c.id, v)"
              @option="(i) => { focus(c.id); hovered = i }"
            />
          </div>
        </FieldInput>
      </div>
    </template>
  </div>
  <aside v-if="help" class="help" aria-live="polite">{{ help }}</aside>
</template>
