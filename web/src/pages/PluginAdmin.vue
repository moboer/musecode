<script setup lang="ts">
import { onMounted, ref } from 'vue'

interface PluginInfo {
  id: string
  version: string
  dependencies: string[]
  state: string
  consecutive_panics: number
}

const plugins = ref<PluginInfo[]>([])
const message = ref('')

function authHeaders() {
  return { Authorization: `Bearer ${localStorage.getItem('sb_token') ?? ''}` }
}

async function load() {
  const res = await fetch('/api/plugins', { headers: authHeaders() })
  const env = await res.json()
  plugins.value = env.data ?? []
}

async function act(id: string, action: 'enable' | 'disable' | 'uninstall') {
  message.value = ''
  const res = await fetch(`/api/plugins/${id}/${action}`, { method: 'POST', headers: authHeaders() })
  const env = await res.json()
  if (env.code !== 0) {
    // e.g. code 1005: disabling an upstream plugin with enabled dependents
    message.value = `${env.reason}（target: ${env.target ?? id}）`
  }
  await load()
  // Plugin state changed: menus (M09) may have gained/lost entries.
  window.dispatchEvent(new Event('sb:menus-changed'))
}

onMounted(load)
</script>

<template>
  <div>
    <h2>插件管理（M01）</h2>
    <p v-if="message" style="color:#b00">{{ message }}</p>
    <table border="1" cellspacing="0" cellpadding="8">
      <thead>
        <tr><th>ID</th><th>版本</th><th>依赖</th><th>状态</th><th>连续 Panic</th><th>操作</th></tr>
      </thead>
      <tbody>
        <tr v-for="p in plugins" :key="p.id">
          <td>{{ p.id }}</td>
          <td>{{ p.version }}</td>
          <td>{{ (p.dependencies ?? []).join(', ') || '—' }}</td>
          <td>{{ p.state }}</td>
          <td>{{ p.consecutive_panics }}</td>
          <td>
            <button :disabled="p.state === 'enabled'" @click="act(p.id, 'enable')">启用</button>
            <button :disabled="p.state !== 'enabled'" @click="act(p.id, 'disable')">关闭</button>
            <button @click="act(p.id, 'uninstall')">卸载</button>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
