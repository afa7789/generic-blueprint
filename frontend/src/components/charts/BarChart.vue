<script setup lang="ts">
/**
 * Bar chart (FEAT-096) - pure SVG, no charting dependency.
 *
 * Bar colors come from the token palette (`./chart`). Category labels and values
 * are rendered as text, so the chart does not depend on color alone. Non-finite
 * values are dropped; non-positive ones keep their label and draw no bar.
 */
import { computed } from 'vue'
import { chartColor, type ChartDatum } from './chart'

const props = withDefaults(
  defineProps<{
    label: string
    bars: ChartDatum[]
    width?: number
    height?: number
    format?: (value: number) => string
  }>(),
  { width: 480, height: 200, format: (value: number) => String(value) },
)

const PAD_X = 8
const PAD_TOP = 20
const PAD_BOTTOM = 24

const baseline = computed(() => props.height - PAD_BOTTOM)

const bars = computed(() => {
  const drawn = props.bars.filter((bar) => Number.isFinite(bar.value))
  if (drawn.length === 0) return []

  const max = Math.max(...drawn.map((bar) => bar.value), 0)
  const slot = (props.width - PAD_X * 2) / drawn.length
  const width = Math.min(slot * 0.6, 48)
  const maxHeight = props.height - PAD_TOP - PAD_BOTTOM

  return drawn.map((bar, index) => {
    const barHeight = max > 0 && bar.value > 0 ? (bar.value / max) * maxHeight : 0
    return {
      label: bar.label,
      value: bar.value,
      color: chartColor(index),
      x: PAD_X + slot * index + (slot - width) / 2,
      width,
      height: barHeight,
      y: baseline.value - barHeight,
      valueY: baseline.value - barHeight - 4,
      labelY: baseline.value + 16,
    }
  })
})

const description = computed(() =>
  bars.value.length === 0
    ? props.label
    : `${props.label}: ${bars.value
        .map((bar) => `${bar.label} ${props.format(bar.value)}`)
        .join(', ')}`,
)
</script>

<template>
  <svg
    class="bar-chart"
    :viewBox="`0 0 ${width} ${height}`"
    :width="width"
    :height="height"
    role="img"
    :aria-label="description"
  >
    <line
      class="bar-chart__axis"
      :x1="0"
      :y1="baseline"
      :x2="width"
      :y2="baseline"
    />
    <g v-for="bar in bars" :key="bar.label">
      <rect
        v-if="bar.height > 0"
        class="bar-chart__bar"
        :x="bar.x"
        :y="bar.y"
        :width="bar.width"
        :height="bar.height"
        :fill="bar.color"
      >
        <title>{{ bar.label }}: {{ format(bar.value) }}</title>
      </rect>
      <text v-if="bar.height > 0" class="bar-chart__value" :x="bar.x + bar.width / 2" :y="bar.valueY">
        {{ format(bar.value) }}
      </text>
      <text class="bar-chart__label" :x="bar.x + bar.width / 2" :y="bar.labelY">{{ bar.label }}</text>
    </g>
  </svg>
</template>

<style scoped>
.bar-chart {
  display: block;
  max-width: 100%;
  height: auto;
  color: var(--color-text);
}

.bar-chart__axis {
  stroke: var(--color-border);
  stroke-width: 1;
}

.bar-chart__value,
.bar-chart__label {
  /* Category and value labels are data, not meta copy: they ride the text token
   * so they clear AA on the chart background in both themes. */
  fill: var(--color-text);
  font-size: var(--font-size-xs);
  text-anchor: middle;
}

.bar-chart__value {
  fill: var(--color-text-heading);
  font-variant-numeric: tabular-nums;
}
</style>
