<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { syncMenus, type MenuEntry } from './router'

const router = useRouter()
const route = useRoute()
const menus = ref<MenuEntry[]>([])

async function refreshMenus() {
  menus.value = await syncMenus()
  // If the page we are on lost its route (its plugin was just disabled),
  // fall back to plugin admin instead of a blank view.
  const known = ['/', '/login', '/plugins']
  if (!known.includes(route.path) && !router.getRoutes().some(r => r.path === route.path)) {
    router.push('/plugins')
  }
}

function logout() {
  localStorage.removeItem('sb_token')
  menus.value = []
  router.push('/login')
}

onMounted(() => {
  refreshMenus()
  window.addEventListener('sb:menus-changed', refreshMenus)
})
onUnmounted(() => window.removeEventListener('sb:menus-changed', refreshMenus))
watch(() => route.path, refreshMenus)
</script>

<template>
  <div>
    <header style="display:flex;gap:16px;align-items:center;padding:12px 20px;border-bottom:1px solid #ddd">
      <strong>system-base</strong>
      <router-link to="/plugins">插件管理</router-link>
      <router-link v-for="m in menus" :key="m.path" :to="m.path">{{ m.title }}</router-link>
      <span style="flex:1"></span>
      <button @click="logout">退出</button>
    </header>
    <main style="padding:20px">
      <router-view />
    </main>
  </div>
</template>
