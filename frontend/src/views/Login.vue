<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { ApiError } from '../services/api'

const router = useRouter()
const auth = useAuthStore()

const email = ref('')
const password = ref('')
const error = ref('')
const loading = ref(false)

async function handleLogin() {
  error.value = ''
  loading.value = true
  try {
    await auth.login(email.value, password.value)
    if (auth.isAdmin) {
      router.push('/admin')
    } else if (auth.isOperator) {
      router.push('/operator')
    } else {
      router.push('/user/profile')
    }
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : 'Login failed'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="auth-page">
    <div class="auth-card">
      <h2>Sign in</h2>
      <form @submit.prevent="handleLogin">
        <div class="field">
          <label for="email">Email</label>
          <input id="email" v-model="email" type="email" placeholder="you@example.com" :disabled="loading" required />
        </div>
        <div class="field">
          <label for="password">Password</label>
          <input id="password" v-model="password" type="password" placeholder="Password" :disabled="loading" required />
        </div>
        <p v-if="error" class="error">{{ error }}</p>
        <button type="submit" :disabled="loading">{{ loading ? 'Signing in...' : 'Sign in' }}</button>
      </form>
      <div class="links">
        <router-link to="/forgot-password">Forgot password?</router-link>
        <span>·</span>
        <router-link to="/register">Create account</router-link>
      </div>
    </div>
  </div>
</template>

<style scoped>
.auth-page {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 100svh;
  padding: 24px;
  box-sizing: border-box;
}

.auth-card {
  width: 100%;
  max-width: 400px;
  border: 1px solid var(--color-border);
  border-radius: 10px;
  padding: 32px;
  box-sizing: border-box;
  text-align: left;
}

.auth-card h2 {
  margin-bottom: 24px;
}

form {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

label {
  font-size: 14px;
  color: var(--color-text);
}

input {
  padding: 10px 14px;
  border: 1px solid var(--color-border);
  border-radius: 6px;
  font-size: 16px;
  background: var(--color-surface);
  color: var(--color-text-heading);
}

input:focus {
  outline: none;
  border-color: var(--color-accent);
}

button {
  padding: 12px;
  background: var(--color-accent);
  color: var(--color-text-on-accent);
  border: none;
  border-radius: 6px;
  font-size: 16px;
  cursor: pointer;
  transition: opacity 0.2s;
}

button:hover:not(:disabled) {
  opacity: 0.9;
}

button:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.links {
  display: flex;
  gap: 8px;
  justify-content: center;
  margin-top: 20px;
  font-size: 14px;
  color: var(--color-text);
}

.links a {
  color: var(--color-accent);
  text-decoration: none;
}

.links a:hover {
  text-decoration: underline;
}
</style>
