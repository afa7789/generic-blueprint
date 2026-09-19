import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import DonutChart from '../DonutChart.vue'
import { chartColor } from '../chart'

const pitch = (element: { attributes: (name: string) => string | undefined }) => ({
  length: Number(element.attributes('stroke-dasharray')?.split(' ')[0]),
  offset: Number(element.attributes('stroke-dashoffset')),
})

describe('DonutChart', () => {
  it('draws one arc per positive slice, in palette order', () => {
    const wrapper = mount(DonutChart, {
      props: {
        label: 'Receita por plano',
        slices: [
          { label: 'Mensal', value: 30 },
          { label: 'Anual', value: 70 },
        ],
      },
    })

    const arcs = wrapper.findAll('circle.donut-chart__slice')
    expect(arcs).toHaveLength(2)
    expect(arcs[0].attributes('stroke')).toBe(chartColor(0))
    expect(arcs[1].attributes('stroke')).toBe(chartColor(1))
  })

  it('sizes every arc by its share and chains them without a gap', () => {
    const wrapper = mount(DonutChart, {
      props: {
        label: 'Receita por plano',
        slices: [
          { label: 'Mensal', value: 30 },
          { label: 'Anual', value: 70 },
        ],
      },
    })

    const [first, second] = wrapper.findAll('circle.donut-chart__slice')
    const a = pitch(first)
    const b = pitch(second)

    expect(b.length / a.length).toBeCloseTo(70 / 30)
    expect(b.offset).toBe(-a.length)
  })

  it('shows labels, formatted values and shares as text, not only as color', () => {
    const wrapper = mount(DonutChart, {
      props: {
        label: 'Receita por plano',
        slices: [
          { label: 'Mensal', value: 30 },
          { label: 'Anual', value: 70 },
        ],
        format: (value: number) => `R$ ${value}`,
      },
    })

    const text = wrapper.text()
    expect(text).toContain('Mensal')
    expect(text).toContain('R$ 70')
    expect(text).toContain('30%')
    expect(text).toContain('70%')
    expect(wrapper.get('svg').attributes('aria-label')).toBe(
      'Receita por plano: Mensal R$ 30 (30%), Anual R$ 70 (70%)',
    )
  })

  it('drops slices that cannot be drawn and keeps the rest', () => {
    const wrapper = mount(DonutChart, {
      props: {
        label: 'Receita',
        slices: [
          { label: 'Zero', value: 0 },
          { label: 'Negativo', value: -10 },
          { label: 'Invalido', value: Number.NaN },
          { label: 'Valido', value: 10 },
        ],
      },
    })

    expect(wrapper.findAll('circle.donut-chart__slice')).toHaveLength(1)
    expect(wrapper.text()).toContain('Valido')
    expect(wrapper.text()).not.toContain('Zero')
  })

  it('renders the empty ring when there is nothing to draw', () => {
    const wrapper = mount(DonutChart, {
      props: { label: 'Receita', slices: [{ label: 'Zero', value: 0 }] },
    })

    expect(wrapper.findAll('circle.donut-chart__slice')).toHaveLength(0)
    expect(wrapper.find('circle.donut-chart__track').exists()).toBe(true)
    expect(wrapper.find('ul').exists()).toBe(false)
    expect(wrapper.get('svg').attributes('aria-label')).toBe('Receita')
  })
})
