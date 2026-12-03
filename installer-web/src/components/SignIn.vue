<script setup lang="ts">
import { ref } from 'vue'

defineProps<{ error?: string }>()
const emit = defineEmits<{ submit: [code: string] }>()
const code = ref('')
</script>

<template>
  <form class="signin" @submit.prevent="emit('submit', code)">
    <h1>Sign in</h1>
    <p>Enter the code shown on the console of the machine.</p>
    <label for="code">Code</label>
    <input
      id="code"
      v-model="code"
      autocomplete="one-time-code"
      autocapitalize="characters"
      spellcheck="false"
      placeholder="XXXX-XXXX"
      autofocus
    />
    <div v-if="error" class="error" role="alert">{{ error }}</div>
    <button type="submit" class="primary" :disabled="!code.trim()">Sign in</button>
    <p class="note">The browser warns about the certificate because the installer signs its own. Compare its SHA-256 fingerprint with the one on the console.</p>
  </form>
</template>
