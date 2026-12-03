<script setup lang="ts">
// The frame of every screen: the header, the list of pages, the page and
// its buttons.
defineProps<{ version?: string; pages?: { name: string; state: 'done' | 'current' | 'pending' }[] }>()
</script>

<template>
  <div class="shell">
    <header class="bar">
      <span class="brand">Harvester <span class="product">Installer</span></span>
      <span class="version">{{ version }}</span>
    </header>
    <nav v-if="pages?.length" class="pages" aria-label="Installation steps">
      <ol>
        <li v-for="p in pages" :key="p.name" :class="p.state" :aria-current="p.state === 'current' ? 'step' : undefined">
          <span class="mark" aria-hidden="true">{{ p.state === 'done' ? '✓' : '' }}</span>{{ p.name }}
        </li>
      </ol>
    </nav>
    <main class="content">
      <slot name="banner" />
      <slot />
    </main>
    <footer v-if="$slots.actions" class="actions"><slot name="actions" /></footer>
  </div>
</template>
