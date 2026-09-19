<script setup lang="ts">
/**
 * Donut chart (FEAT-096) - pure SVG, no charting dependency.
 *
 * Colors come from the token palette (`./chart`), so switching theme repaints the
 * arcs. Values are also rendered as text in the legend, so the chart never
 * depends on color alone. Non-positive / non-finite slices are not drawn.
 */
import { computed } from 'vue'
import { chartColor, type ChartDatum } from './chart'

const props = withDefaults(
  defineProps<{
    label: string
    slices: ChartDatum[]
    size?: number
    thickness?: number
    format?: (value: number) => string
  }>(),
  { size: 160, thickness: 24, format: (value: number) => String(value) },
)

const center = computed(() => props.size / 2)
const radius = computed(() => (props.size - props.thickness) / 2)
const circumference = computed(() => 2 * Math.PI * radius.value)

const segments = computed(() => {
  const drawn = props.slices.filter((slice) => Number.isFinite(slice.value) && slice.value > 0)
  const total = drawn.reduce((sum, slice) => sum + slice.value, 0)
  if (total <= 0) return []

  let offset = 0
  return drawn.map((slice, index) => {
    const length = (slice.value / total) * circumference.value
    const segment = {
      label: slice.label,
      value: slice.value,
      color: chartColor(index),
      percent: `${Math.round((slice.value / total) * 100)}%`,
      dash: `${length} ${circumference.value - length}`,
      offset,
    }
    offset += length
    return segment
  })
})

const description = computed(() =>
  segments.value.length === 0
    ? props.label
    : `${props.label}: ${segments.value
        .map((segment) => `${segment.label} ${props.format(segment.value)} (${segment.percent})`)
        .join(', ')}`,
)
</script>

<template>
  <div class="donut-chart">
    <svg
      class="donut-chart__svg"
      :viewBox="`0 0 ${size} ${size}`"
      :width="size"
      :height="size"
      role="img"
      :aria-label="description"
    >
      <circle
        class="donut-chart__track"
        :cx="center"
        :cy="center"
        :r="radius"
        :stroke-width="thickness"
        fill="none"
      />
      <circle
        v-for="segment in segments"
        :key="segment.label"
        class="donut-chart__slice"
        :cx="center"
        :cy="center"
        :r="radius"
        :stroke="segment.color"
        :stroke-width="thickness"
        :stroke-dasharray="segment.dash"
        :stroke-dashoffset="-segment.offset"
        :transform="`rotate(-90 ${center} ${center})`"
        fill="none"
      >
        <title>{{ segment.label }}: {{ format(segment.value) }} ({{ segment.percent }})</title>
      </circle>
    </svg>

    <ul v-if="segments.length" class="donut-chart__legend">
      <li v-for="segment in segments" :key="segment.label" class="donut-chart__legend-item">
        <span
          class="donut-chart__swatch"
          :style="{ background: segment.color }"
          aria-hidden="true"
        ></span>
        <span class="donut-chart__legend-label">{{ segment.label }}</span>
        <span class="donut-chart__legend-value">{{ format(segment.value) }}</span>
        <span class="donut-chart__legend-percent">{{ segment.percent }}</span>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.donut-chart {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-4);
  align-items: center;
  color: var(--color-text);
}

.donut-chart__svg {
  flex: none;
}

.donut-chart__track {
  stroke: var(--color-surface-subtle);
}

.donut-chart__legend {
  display: grid;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-snug);
  list-style: none;
}

.donut-chart__legend-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.donut-chart__swatch {
  flex: none;
  width: var(--space-3);
  height: var(--space-3);
  border-radius: var(--radius-xs);
}

.donut-chart__legend-label {
  color: var(--color-text);
}

.donut-chart__legend-value {
  color: var(--color-text-heading);
  font-variant-numeric: tabular-nums;
  font-weight: var(--font-weight-medium);
  margin-inline-start: auto;
}

.donut-chart__legend-percent {
  color: var(--color-text);
  font-variant-numeric: tabular-nums;
}
</style>
