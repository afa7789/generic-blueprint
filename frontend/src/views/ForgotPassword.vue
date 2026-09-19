<script setup lang="ts">
import { ref } from 'vue'
import { useAuthStore } from '../stores/auth'
import { ApiError } from '../services/api'

const auth = useAuthStore()

const email = ref('')
const error = ref('')
const success = ref(false)
const loading = ref(false)

async function handleForgotPassword() {
  error.value = ''
  loading.value = true
  try {
    await auth.forgotPassword(email.value)
    success.value = true
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : 'Request failed'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="auth-page">
    <div class="auth-card">
      <h2>Reset password</h2>
      <div v-if="success" class="success">
        <p>Check your email for a password reset link.</p>
        <router-link to="/login">Back to sign in</router-link>
      </div>
      <form v-else @submit.prevent="handleForgotPassword">
        <p class="hint">Enter your email and we'll send you a reset link.</p>
        <div class="field">
          <label for="email">Email</label>
          <input id="email" v-model="email" type="email" placeholder="you@example.com" :disabled="loading" required />
        </div>
        <p v-if="error" class="error">{{ error }}</p>
        <button type="submit" :disabled="loading">{{ loading ? 'Sending...' : 'Send reset link' }}</button>
        <div class="links">
          <router-link to="/login">Back to sign in</router-link>
        </div>
      </form>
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

.hint {
  font-size: 14px;
  color: var(--color-text);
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

.success {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.success p {
  color: var(--color-success);
}

.links {
  text-align: center;
  font-size: 14px;
}

.links a,
.success a {
  color: var(--color-accent);
  text-decoration: none;
  font-size: 14px;
}

.links a:hover,
.success a:hover {
  text-decoration: underline;
}
</style>
