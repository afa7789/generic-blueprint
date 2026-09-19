import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import BarChart from '../BarChart.vue'
import { chartColor } from '../chart'

function mountBars(bars: Array<{ label: string; value: number }>) {
  return mount(BarChart, {
    props: { label: 'Pedidos por dia', bars, format: (value: number) => String(value) },
  })
}

describe('BarChart', () => {
  it('draws one bar per value, in palette order, sitting on the axis', () => {
    const wrapper = mountBars([
      { label: 'Seg', value: 20 },
      { label: 'Ter', value: 10 },
    ])

    const baseline = Number(wrapper.get('line.bar-chart__axis').attributes('y1'))
    const bars = wrapper.findAll('rect.bar-chart__bar')

    expect(bars).toHaveLength(2)
    expect(bars[0].attributes('fill')).toBe(chartColor(0))
    expect(bars[1].attributes('fill')).toBe(chartColor(1))

    for (const bar of bars) {
      const y = Number(bar.attributes('y'))
      const height = Number(bar.attributes('height'))
      expect(y + height).toBeCloseTo(baseline)
    }
  })

  it('sizes the bars by their value', () => {
    const wrapper = mountBars([
      { label: 'Seg', value: 20 },
      { label: 'Ter', value: 10 },
    ])

    const [first, second] = wrapper.findAll('rect.bar-chart__bar')
    expect(Number(second.attributes('height'))).toBeCloseTo(Number(first.attributes('height')) / 2)
  })

  it('shows categories and formatted values as text', () => {
    const wrapper = mount(BarChart, {
      props: {
        label: 'Receita por dia',
        bars: [
          { label: 'Seg', value: 200 },
          { label: 'Ter', value: 100 },
        ],
        format: (value: number) => `R$ ${value}`,
      },
    })

    expect(wrapper.text()).toContain('Seg')
    expect(wrapper.text()).toContain('R$ 200')
    expect(wrapper.get('svg').attributes('aria-label')).toBe(
      'Receita por dia: Seg R$ 200, Ter R$ 100',
    )
  })

  it('keeps the category of a bar it cannot draw', () => {
    const wrapper = mountBars([
      { label: 'Seg', value: 20 },
      { label: 'Ter', value: 0 },
      { label: 'Qua', value: Number.NaN },
    ])

    expect(wrapper.findAll('rect.bar-chart__bar')).toHaveLength(1)
    const labels = wrapper.findAll('text.bar-chart__label').map((text) => text.text())
    expect(labels).toEqual(['Seg', 'Ter'])
  })

  it('draws no bar for empty data', () => {
    const wrapper = mountBars([])

    expect(wrapper.findAll('rect.bar-chart__bar')).toHaveLength(0)
    expect(wrapper.get('svg').attributes('aria-label')).toBe('Pedidos por dia')
  })
})
