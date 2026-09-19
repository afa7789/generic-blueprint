import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import SeriesChart from '../SeriesChart.vue'
import { chartColor } from '../chart'

const points = (wrapper: ReturnType<typeof mount>) =>
  wrapper.findAll('circle.series-chart__point').map((point) => ({
    x: Number(point.attributes('cx')),
    y: Number(point.attributes('cy')),
    fill: point.attributes('fill'),
  }))

describe('SeriesChart', () => {
  it('plots one marker per point, in data order from left to right', () => {
    const wrapper = mount(SeriesChart, {
      props: {
        label: 'Receita',
        points: [
          { label: 'Seg', value: 10 },
          { label: 'Ter', value: 30 },
          { label: 'Qua', value: 20 },
        ],
      },
    })

    const plotted = points(wrapper)
    expect(plotted).toHaveLength(3)
    expect(plotted.map((point) => point.x)).toEqual([...plotted.map((point) => point.x)].sort((a, b) => a - b))
    expect(plotted[0].fill).toBe(chartColor(0))
    expect(wrapper.get('polyline').attributes('stroke')).toBe(chartColor(0))
  })

  it('maps a larger value to a higher point', () => {
    const wrapper = mount(SeriesChart, {
      props: {
        label: 'Receita',
        points: [
          { label: 'Seg', value: 10 },
          { label: 'Ter', value: 30 },
        ],
      },
    })

    const [low, high] = points(wrapper)
    expect(high.y).toBeLessThan(low.y)
  })

  it('keeps a flat series on a single line inside the plot area', () => {
    const wrapper = mount(SeriesChart, {
      props: {
        label: 'Receita',
        points: [
          { label: 'Seg', value: 10 },
          { label: 'Ter', value: 10 },
        ],
        height: 200,
      },
    })

    const plotted = points(wrapper)
    expect(plotted[0].y).toBe(plotted[1].y)
    expect(plotted[0].y).toBeGreaterThan(0)
    expect(plotted[0].y).toBeLessThan(200)
  })

  it('renders a single point without a line', () => {
    const wrapper = mount(SeriesChart, {
      props: { label: 'Receita', points: [{ label: 'Seg', value: 10 }] },
    })

    expect(points(wrapper)).toHaveLength(1)
    expect(wrapper.find('polyline').exists()).toBe(false)
  })

  it('shows labels and formatted values as text', () => {
    const wrapper = mount(SeriesChart, {
      props: {
        label: 'Receita por dia',
        points: [
          { label: 'Seg', value: 200 },
          { label: 'Ter', value: 100 },
        ],
        format: (value: number) => `R$ ${value}`,
      },
    })

    expect(wrapper.text()).toContain('Seg')
    expect(wrapper.get('svg').attributes('aria-label')).toBe(
      'Receita por dia: Seg R$ 200, Ter R$ 100',
    )
  })

  it('drops points that cannot be plotted', () => {
    const wrapper = mount(SeriesChart, {
      props: {
        label: 'Receita',
        points: [
          { label: 'Seg', value: 10 },
          { label: 'Ter', value: Number.NaN },
          { label: 'Qua', value: Number.POSITIVE_INFINITY },
        ],
      },
    })

    expect(points(wrapper)).toHaveLength(1)
    expect(wrapper.get('svg').attributes('aria-label')).toBe('Receita: Seg 10')
  })
})

describe('SeriesChart label anchoring', () => {
  it('grows the end labels inwards so they stay inside the viewBox', () => {
    const wrapper = mount(SeriesChart, {
      props: {
        label: 'Receita',
        points: [
          { label: 'Junho', value: 10 },
          { label: 'Julho', value: 20 },
          { label: 'Agosto', value: 30 },
        ],
      },
    })

    const anchors = wrapper.findAll('text.series-chart__label').map((text) => text.attributes('text-anchor'))
    expect(anchors).toEqual(['start', 'middle', 'end'])
  })
})
