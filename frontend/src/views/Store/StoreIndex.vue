<template>
  <div class="store-index">
    <div class="store-header">
      <h1>Store</h1>
      <select v-model="selectedCategory" @change="fetchProducts(1)" class="category-filter">
        <option value="">All Categories</option>
        <option v-for="cat in categories" :key="cat.id" :value="cat.id">{{ cat.name }}</option>
      </select>
    </div>

    <div v-if="loading" class="loading">Loading products...</div>
    <div v-else-if="error" class="error">{{ error }}</div>
    <EmptyState v-else-if="products.length === 0" title="No products found." icon="fa-store" />
    <div v-else class="product-grid">
      <div
        v-for="product in products"
        :key="product.id"
        class="product-card"
        @click="$router.push(`/store/${product.id}`)"
      >
        <div class="product-image">
          <img
            v-if="product.images && product.images.length"
            :src="product.images[0]"
            :alt="product.name"
          />
          <div v-else class="product-image-placeholder">No Image</div>
          <span v-if="product.is_pre_sale" class="presale-overlay"><StatusBadge tone="info" label="Pre-Sale" /></span>
        </div>
        <div class="product-info">
          <h3 class="product-name">{{ product.name }}</h3>
          <p class="product-price">{{ formatCurrency(product.price) }}</p>
        </div>
      </div>
    </div>

    <div v-if="totalPages > 1" class="pagination">
      <button :disabled="page === 1" @click="fetchProducts(page - 1)" class="btn btn-ghost">Previous</button>
      <span>Page {{ page }} of {{ totalPages }}</span>
      <button :disabled="page === totalPages" @click="fetchProducts(page + 1)" class="btn btn-ghost">Next</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api } from '../../services/api'
import StatusBadge from '../../components/common/StatusBadge.vue'
import EmptyState from '../../components/common/EmptyState.vue'
import { formatCurrency } from '../../utils/currency'

interface Product {
  id: string
  name: string
  price: number
  images: string[]
  is_pre_sale: boolean
  category_id: string
}

interface Category {
  id: string
  name: string
}

interface ProductsResponse {
  data: Product[]
  total: number
}

const products = ref<Product[]>([])
const categories = ref<Category[]>([])
const selectedCategory = ref('')
const loading = ref(false)
const error = ref('')
const page = ref(1)
const totalPages = ref(1)
const limit = 12

async function fetchProducts(p = 1) {
  loading.value = true
  error.value = ''
  try {
    let url = `/api/v1/products?page=${p}&limit=${limit}`
    if (selectedCategory.value) url += `&category_id=${selectedCategory.value}`
    const data = await api.get<ProductsResponse>(url)
    products.value = data.data || []
    page.value = p
    totalPages.value = Math.ceil((data.total || 0) / limit)
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load products'
  } finally {
    loading.value = false
  }
}

async function fetchCategories() {
  try {
    const data = await api.get<{ data?: Category[] } | Category[]>('/api/v1/categories')
    categories.value = (data as { data?: Category[] }).data || (Array.isArray(data) ? data : []) || []
  } catch {
    // categories optional
  }
}

onMounted(() => {
  fetchProducts()
  fetchCategories()
})
</script>

<style scoped>
.store-index {
  padding: 32px;
  text-align: left;
}

.store-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 24px;
  flex-wrap: wrap;
  gap: 12px;
}

.store-header h1 {
  margin: 0;
}

.category-filter {
  padding: 8px 12px;
  border: 1px solid var(--color-border);
  border-radius: 6px;
  background: var(--color-surface);
  color: var(--color-text);
  font-size: 14px;
  cursor: pointer;
}

.product-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 24px;
}

@media (max-width: 1024px) {
  .product-grid {
    grid-template-columns: repeat(2, 1fr);
  }
}

@media (max-width: 600px) {
  .product-grid {
    grid-template-columns: 1fr;
  }
  .store-index {
    padding: 20px;
  }
}

.product-card {
  border: 1px solid var(--color-border);
  border-radius: 8px;
  overflow: hidden;
  cursor: pointer;
  transition: box-shadow 0.2s;
  background: var(--color-surface);
}

.product-card:hover {
  box-shadow: var(--shadow-md);
}

.product-image {
  position: relative;
  aspect-ratio: 4/3;
  background: var(--color-surface-sunken);
  overflow: hidden;
}

.product-image img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.product-image-placeholder {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--color-text);
  font-size: 14px;
}

.presale-overlay {
  position: absolute;
  top: var(--space-2);
  right: var(--space-2);
}

.product-info {
  padding: 16px;
}

.product-name {
  margin: 0 0 8px;
  font-size: 16px;
  color: var(--color-text-heading);
  font-weight: 500;
}

.product-price {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  color: var(--color-accent);
}

.pagination {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 16px;
  margin-top: 32px;
}

.loading {
  color: var(--color-text-muted);
  padding: 40px;
  text-align: center;
}

</style>
