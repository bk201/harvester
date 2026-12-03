<script setup lang="ts">
// A dialog over the page that asks before going on; Cancel has the focus
// at first.
import { onMounted, ref } from 'vue'

defineProps<{ title: string; confirm: string }>()
const emit = defineEmits<{ confirm: []; cancel: [] }>()
const cancel = ref<HTMLButtonElement>()
onMounted(() => cancel.value?.focus())
</script>

<template>
  <div class="overlay" @keydown.esc="emit('cancel')">
    <div class="dialog" role="alertdialog" aria-modal="true" aria-labelledby="dialog-title">
      <h2 id="dialog-title">{{ title }}</h2>
      <div class="body"><slot /></div>
      <div class="buttons">
        <button ref="cancel" type="button" @click="emit('cancel')">Cancel</button>
        <button type="button" class="primary" @click="emit('confirm')">{{ confirm }}</button>
      </div>
    </div>
  </div>
</template>
