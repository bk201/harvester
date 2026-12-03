<script setup lang="ts">
defineProps<{ controller: string }>()
const emit = defineEmits<{ take: [] }>()
</script>

<template>
  <div class="banner" role="status">
    <span>Controlled from <strong>{{ controller }}</strong>. This page is read-only.</span>
    <button type="button" @click="emit('take')">Take control</button>
  </div>
</template>
