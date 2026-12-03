<script setup lang="ts">
// One field of a page, shown with the widget its data calls for.
import { computed } from 'vue'
import type { WizardField } from '../api/types.gen'
import { detailColumns, splitValues, widgetFor } from '../widgets'

const props = defineProps<{ field: WizardField; value: string; error?: string; disabled?: boolean }>()
const emit = defineEmits<{ change: [value: string]; option: [index: number] }>()

const widget = computed(() => widgetFor(props.field))
const options = computed(() => props.field.options ?? [])
const columns = computed(() => detailColumns(options.value.map((o) => o.detail)))
// The grid of a list: the mark, the text, the detail columns and a filler.
const listColumns = computed(() => `auto auto ${'auto '.repeat(columns.value[0]?.length ?? 0)}1fr`)
const checked = computed(() => splitValues(props.value))

function toggle(v: string) {
  const set = new Set(checked.value)
  if (set.has(v)) {
    set.delete(v)
  } else {
    set.add(v)
  }
  // Keep the order of the options.
  emit('change', options.value.map((o) => o.value).filter((o) => set.has(o)).join(','))
}
</script>

<template>
  <div class="field" :class="{ invalid: error }">
    <div class="label" :id="`${field.id}-label`">{{ field.label }}</div>
    <div class="value">
      <input
        v-if="widget === 'text' || widget === 'password'"
        :id="field.id"
        :type="widget === 'password' ? 'password' : 'text'"
        :value="value"
        :placeholder="field.placeholder"
        :disabled="disabled"
        :aria-labelledby="`${field.id}-label`"
        autocomplete="off"
        spellcheck="false"
        @input="emit('change', ($event.target as HTMLInputElement).value)"
      />

      <div v-else-if="widget === 'radio'" class="radio" role="radiogroup" :aria-labelledby="`${field.id}-label`">
        <button
          v-for="o in options"
          :key="o.value"
          type="button"
          role="radio"
          :aria-checked="o.value === value"
          :class="{ chosen: o.value === value }"
          :disabled="disabled"
          @click="emit('change', o.value)"
        >
          {{ o.text }}
        </button>
      </div>

      <select
        v-else-if="widget === 'select'"
        :id="field.id"
        :value="value"
        :disabled="disabled"
        :aria-labelledby="`${field.id}-label`"
        @change="emit('change', ($event.target as HTMLSelectElement).value)"
      >
        <option v-for="o in options" :key="o.value" :value="o.value">{{ o.text }}</option>
      </select>

      <div
        v-else
        class="list"
        :style="{ gridTemplateColumns: listColumns }"
        :role="widget === 'list' ? 'radiogroup' : 'group'"
        :aria-labelledby="`${field.id}-label`"
      >
        <template v-for="(o, i) in options" :key="o.value">
          <label class="row" :class="{ chosen: widget === 'list' ? o.value === value : checked.includes(o.value) }" @mouseenter="emit('option', i)">
            <span class="mark">
            <input
              v-if="widget === 'list'"
              type="radio"
              :name="field.id"
              :value="o.value"
              :checked="o.value === value"
              :disabled="disabled"
              @change="emit('change', o.value)"
              @focus="emit('option', i)"
            />
            <input
              v-else
              type="checkbox"
              :value="o.value"
              :checked="checked.includes(o.value)"
              :disabled="disabled"
              @change="toggle(o.value)"
              @focus="emit('option', i)"
            />
            </span>
            <span class="text">{{ o.text }}</span>
            <span v-for="(c, j) in columns[i]" :key="j" class="detail">{{ c }}</span>
            <span class="filler" />
          </label>
          <!-- Fields that belong to the chosen option go under it. -->
          <div v-if="widget === 'list' && o.value === value" class="nested"><slot /></div>
        </template>
      </div>

      <div v-if="error" class="error" role="alert">{{ error }}</div>
    </div>
  </div>
</template>
