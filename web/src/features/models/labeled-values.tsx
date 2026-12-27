export interface LabeledValue {
  label: string
  value: string
}

// 只能用 span，因为 LabeledValues 也用在 label 里面，label 里不能放 p 和 dl 这类元素。
export function LabeledValues({ items, className = '' }: { items: LabeledValue[], className?: string }) {
  return (
    <span className={`flex flex-wrap gap-x-4 gap-y-1 text-13 text-gray-900 ${className}`}>
      {items.map(item => (
        <span key={item.label}>
          {item.label}
          {' '}
          <span className="text-gray-1000 tabular-nums">{item.value}</span>
        </span>
      ))}
    </span>
  )
}
