<script setup lang="ts">
import type { SummarySection } from '../api/types.gen'

defineProps<{ sections: SummarySection[] }>()
</script>

<template>
  <div class="summary">
    <section v-for="s in sections" :key="s.title">
      <h3 class="section">{{ s.title }}</h3>
      <dl>
        <template v-for="item in s.items" :key="item.label">
          <dt>{{ item.label }}</dt>
          <dd>{{ item.value }}</dd>
        </template>
      </dl>
    </section>
  </div>
</template>
