<script setup lang="ts">
defineProps<{ warnings: string[] }>()
</script>

<template>
  <div class="warnings" role="alert">
    <ul>
      <li v-for="w in warnings" :key="w">{{ w }}</li>
    </ul>
  </div>
</template>
