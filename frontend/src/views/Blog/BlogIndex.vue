<template>
  <div class="blog-index">
    <h1>Blog</h1>

    <div v-if="loading" class="loading">Loading posts...</div>
    <div v-else-if="error" class="error">{{ error }}</div>
    <EmptyState v-else-if="posts.length === 0" title="No posts yet." icon="fa-newspaper" />
    <div v-else class="posts-grid">
      <div
        v-for="post in posts"
        :key="post.id"
        class="post-card"
        @click="$router.push(`/blog/${post.slug}`)"
      >
        <div class="post-cover">
          <img v-if="post.cover_image" :src="post.cover_image" :alt="post.title" />
          <div v-else class="cover-placeholder"></div>
        </div>
        <div class="post-body">
          <p class="post-date">{{ formatDate(post.published_at || post.created_at) }}</p>
          <h2 class="post-title">{{ post.title }}</h2>
          <p class="post-excerpt">{{ post.excerpt }}</p>
        </div>
      </div>
    </div>

    <div v-if="totalPages > 1" class="pagination">
      <button :disabled="page === 1" @click="fetchPosts(page - 1)" class="btn">Previous</button>
      <span>Page {{ page }} of {{ totalPages }}</span>
      <button :disabled="page === totalPages" @click="fetchPosts(page + 1)" class="btn">Next</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { api } from '../../services/api'
import EmptyState from '../../components/common/EmptyState.vue'
import { formatDate } from '../../utils/format'

interface Post {
  id: string
  title: string
  slug: string
  excerpt: string
  cover_image: string | null
  published_at: string | null
  created_at: string
}

interface PostsResponse {
  data?: Post[]
  posts?: Post[]
  total: number
  page: number
  limit: number
}

const posts = ref<Post[]>([])
const loading = ref(false)
const error = ref('')
const page = ref(1)
const totalPages = ref(1)
const limit = 10

async function fetchPosts(p = 1) {
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<PostsResponse>(`/api/v1/blog?page=${p}&limit=${limit}`)
    posts.value = data.data || data.posts || []
    page.value = data.page || p
    totalPages.value = Math.ceil((data.total || 0) / limit)
  } catch (e: unknown) {
    error.value = e instanceof Error ? e.message : 'Failed to load posts'
  } finally {
    loading.value = false
  }
}

onMounted(() => fetchPosts())
</script>

<style scoped>
.blog-index {
  padding: 32px;
  text-align: left;
  max-width: 900px;
  margin: 0 auto;
}

.loading {
  padding: 40px;
  text-align: center;
  color: var(--color-text-muted);
}

.posts-grid {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.post-card {
  display: grid;
  grid-template-columns: 200px 1fr;
  gap: 20px;
  border: 1px solid var(--color-border);
  border-radius: 8px;
  overflow: hidden;
  cursor: pointer;
  transition: box-shadow 0.2s;
}

.post-card:hover {
  box-shadow: var(--shadow-md);
}

@media (max-width: 600px) {
  .post-card {
    grid-template-columns: 1fr;
  }
  .blog-index {
    padding: 20px;
  }
}

.post-cover {
  aspect-ratio: 4/3;
  overflow: hidden;
  background: var(--color-surface-sunken);
}

.post-cover img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.cover-placeholder {
  width: 100%;
  height: 100%;
  background: var(--color-surface-sunken);
}

.post-body {
  padding: 20px;
}

.post-date {
  margin: 0 0 8px;
  font-size: 13px;
  color: var(--color-text);
}

.post-title {
  margin: 0 0 10px;
  font-size: 20px;
}

.post-excerpt {
  margin: 0;
  color: var(--color-text);
  font-size: 14px;
  line-height: 1.6;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.pagination {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 16px;
  margin-top: 32px;
}

</style>
