<template>
  <div class="product-detail">
    <router-link to="/store" class="back-link">← Back to Store</router-link>

    <div v-if="loading" class="loading">Loading product...</div>
    <div v-else-if="error" class="error">{{ error }}</div>
    <div v-else-if="product" class="product-layout">
      <div class="product-images">
        <img
          v-if="product.images && product.images.length"
          :src="product.images[0]"
          :alt="product.name"
          class="main-image"
        />
        <div v-else class="image-placeholder">No Image</div>
      </div>
      <div class="product-content">
        <div class="product-badges">
          <StatusBadge v-if="product.is_pre_sale" tone="info" label="Pre-Sale" />
        </div>
        <h1>{{ product.name }}</h1>
        <p class="price">{{ formatCurrency(product.price) }}</p>

        <div v-if="product.is_pre_sale && product.pre_sale_available_at" class="presale-info">
          Available from: {{ formatDate(product.pre_sale_available_at) }}
        </div>

        <div class="stock-status">
          <StatusBadge v-if="product.stock > 0" tone="success" :label="`In Stock (${product.stock} available)`" />
          <StatusBadge v-else-if="product.is_pre_sale" tone="info" label="Available for Pre-Sale" />
          <StatusBadge v-else tone="danger" label="Out of Stock" />
        </div>

        <p class="description">{{ product.description }}</p>

        <button
          @click="addToCart"
          class="btn btn-primary"
          :disabled="product.stock === 0 && !product.is_pre_sale"
        >
          {{ product.stock === 0 && !product.is_pre_sale ? 'Out of Stock' : 'Add to Cart' }}
        </button>

        <div v-if="addedMessage" class="added-message">{{ addedMessage }}</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../../services/api'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { useCartStore } from '../../stores/cart'
import { formatCurrency } from '../../utils/currency'
import { formatDate } from '../../utils/format'

interface Product {
  id: string
  name: string
  description: string
  price: number
  stock: number
  images: string[]
  is_pre_sale: boolean
  pre_sale_available_at: string | null
}

const route = useRoute()
const cart = useCartStore()

const product = ref<Product | null>(null)
const loading = ref(false)
const error = ref('')
const addedMessage = ref('')

async function fetchProduct() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<Product>(`/api/v1/products/${route.params.id}`)
    product.value = data
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load product'
  } finally {
    loading.value = false
  }
}

function addToCart() {
  if (!product.value) return
  cart.addItem({
    id: product.value.id,
    name: product.value.name,
    price: product.value.price,
    imageUrl: product.value.images?.[0] || '',
  })
  addedMessage.value = 'Added to cart!'
  setTimeout(() => { addedMessage.value = '' }, 2000)
}

onMounted(fetchProduct)
</script>

<style scoped>
.product-detail {
  padding: 32px;
  text-align: left;
  max-width: 900px;
  margin: 0 auto;
}

.back-link {
  color: var(--color-accent);
  text-decoration: none;
  font-size: 14px;
  display: inline-block;
  margin-bottom: 24px;
}

.back-link:hover {
  text-decoration: underline;
}

.product-layout {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 40px;
  align-items: start;
}

@media (max-width: 700px) {
  .product-layout {
    grid-template-columns: 1fr;
  }
  .product-detail {
    padding: 20px;
  }
}

.product-images .main-image {
  width: 100%;
  border-radius: 8px;
  border: 1px solid var(--color-border);
}

.image-placeholder {
  aspect-ratio: 1;
  background: var(--color-surface-sunken);
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--color-text);
}

.product-badges {
  margin-bottom: 8px;
}

.price {
  font-size: 28px;
  font-weight: 700;
  color: var(--color-accent);
  margin: 8px 0 16px;
}

.presale-info {
  font-size: 14px;
  color: var(--color-text);
  margin-bottom: 12px;
  padding: 8px 12px;
  background: var(--color-accent-bg);
  border-radius: 6px;
}

.stock-status {
  margin-bottom: 16px;
  font-size: 14px;
}

.description {
  color: var(--color-text);
  line-height: 1.6;
  margin-bottom: 24px;
}

.added-message {
  margin-top: 12px;
  color: var(--color-success);
  font-size: 14px;
}

.loading {
  padding: 40px;
  text-align: center;
}

</style>
