export function PhoneDetails({ items }: { items: string[] }) {
  return (
    <p className="mt-1 flex flex-wrap gap-x-3 text-13 font-normal text-gray-900 tabular-nums sm:hidden">
      {items.map(item => <span key={item}>{item}</span>)}
    </p>
  )
}
