<script setup lang="ts">
import { useRouter } from 'vue-router'
const router = useRouter()
function logout() {
  localStorage.removeItem('sb_token')
  router.push('/login')
}
</script>

<template>
  <div>
    <header style="display:flex;gap:16px;align-items:center;padding:12px 20px;border-bottom:1px solid #ddd">
      <strong>system-base</strong>
      <router-link to="/plugins">插件管理</router-link>
      <span style="flex:1"></span>
      <button @click="logout">退出</button>
    </header>
    <main style="padding:20px">
      <router-view />
    </main>
  </div>
</template>
