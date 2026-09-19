<script setup lang="ts">
/**
 * Series (line) chart (FEAT-096) - pure SVG, no charting dependency.
 *
 * The line uses the first token of the palette (`./chart`); every point carries a
 * `<title>` and the series is described in the accessible name, so the data does
 * not depend on color alone. Values are scaled between the series minimum and
 * maximum; a flat series draws a centered line. Non-finite values are dropped.
 */
import { computed } from 'vue'
import { chartColor, type ChartDatum } from './chart'

const props = withDefaults(
  defineProps<{
    label: string
    points: ChartDatum[]
    width?: number
    height?: number
    format?: (value: number) => string
  }>(),
  { width: 480, height: 200, format: (value: number) => String(value) },
)

const PAD_X = 8
const PAD_TOP = 12
const PAD_BOTTOM = 24

const baseline = computed(() => props.height - PAD_BOTTOM)

const points = computed(() => {
  const drawn = props.points.filter((point) => Number.isFinite(point.value))
  if (drawn.length === 0) return []

  const values = drawn.map((point) => point.value)
  const max = Math.max(...values)
  const min = Math.min(...values)
  const plotWidth = props.width - PAD_X * 2
  const plotHeight = props.height - PAD_TOP - PAD_BOTTOM
  const step = drawn.length === 1 ? 0 : plotWidth / (drawn.length - 1)

  const lastIndex = drawn.length - 1
  return drawn.map((point, index) => {
    const ratio = max === min ? 0.5 : (point.value - min) / (max - min)
    // The end labels grow inwards, so a long label is never cut by the viewBox.
    let anchor = 'middle'
    if (drawn.length > 1 && index === 0) anchor = 'start'
    if (index === lastIndex && lastIndex > 0) anchor = 'end'
    return {
      label: point.label,
      value: point.value,
      color: chartColor(0),
      x: drawn.length === 1 ? PAD_X + plotWidth / 2 : PAD_X + step * index,
      y: baseline.value - ratio * plotHeight,
      anchor,
    }
  })
})

const line = computed(() => points.value.map((point) => `${point.x},${point.y}`).join(' '))

/** Single-series line: the first palette color. */
const lineColor = chartColor(0)

const description = computed(() =>
  points.value.length === 0
    ? props.label
    : `${props.label}: ${points.value
        .map((point) => `${point.label} ${props.format(point.value)}`)
        .join(', ')}`,
)
</script>

<template>
  <svg
    class="series-chart"
    :viewBox="`0 0 ${width} ${height}`"
    :width="width"
    :height="height"
    role="img"
    :aria-label="description"
  >
    <line class="series-chart__axis" :x1="0" :y1="baseline" :x2="width" :y2="baseline" />
    <polyline v-if="points.length > 1" class="series-chart__line" :points="line" :stroke="lineColor" />
    <g v-for="point in points" :key="point.label">
      <circle class="series-chart__point" :cx="point.x" :cy="point.y" r="3" :fill="point.color">
        <title>{{ point.label }}: {{ format(point.value) }}</title>
      </circle>
      <text
        class="series-chart__label"
        :x="point.x"
        :y="baseline + 16"
        :text-anchor="point.anchor"
      >
        {{ point.label }}
      </text>
    </g>
  </svg>
</template>

<style scoped>
.series-chart {
  display: block;
  max-width: 100%;
  height: auto;
  color: var(--color-text);
}

.series-chart__axis {
  stroke: var(--color-border);
  stroke-width: 1;
}

.series-chart__line {
  fill: none;
  stroke-linejoin: round;
  stroke-width: 2;
}

.series-chart__point {
  stroke: var(--color-surface);
  stroke-width: 1;
}

.series-chart__label {
  fill: var(--color-text);
  font-size: var(--font-size-xs);
}
</style>
