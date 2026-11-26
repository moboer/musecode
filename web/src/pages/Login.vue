<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'

const username = ref('admin')
const password = ref('')
const error = ref('')
const router = useRouter()

async function submit() {
  error.value = ''
  const res = await fetch('/api/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: username.value, password: password.value })
  })
  const env = await res.json()
  if (env.code === 0 && env.data?.token) {
    localStorage.setItem('sb_token', env.data.token)
    router.push('/plugins')
  } else {
    error.value = env.reason || '登录失败'
  }
}
</script>

<template>
  <form @submit.prevent="submit" style="max-width:320px;margin:40px auto;display:grid;gap:12px">
    <h2>登录</h2>
    <input v-model="username" placeholder="用户名" />
    <input v-model="password" type="password" placeholder="密码" />
    <button type="submit">登录</button>
    <p v-if="error" style="color:red">{{ error }}</p>
  </form>
</template>
