<script setup lang="ts">
import { onMounted, ref } from 'vue'

const result = ref('')
const error = ref('')

async function load() {
  const res = await fetch('/api/demo/echo?q=hello', {
    headers: { Authorization: `Bearer ${localStorage.getItem('sb_token') ?? ''}` }
  })
  const env = await res.json()
  if (env.code !== 0) {
    error.value = env.reason ?? `code ${env.code}`
    return
  }
  result.value = JSON.stringify(env.data)
}

onMounted(load)
</script>

<template>
  <div>
    <h2>演示回显（demo-echo）</h2>
    <p v-if="error" style="color:#b00">{{ error }}</p>
    <p v-else>回显结果：{{ result }}</p>
  </div>
</template>
