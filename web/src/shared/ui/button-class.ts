const variants = {
  primary: 'bg-gray-1000 text-background-100 hover:bg-gray-1000/85',
  secondary: 'raised text-gray-1000 hover:bg-gray-100',
  tertiary: 'text-gray-1000 hover:bg-gray-alpha-200',
  danger: 'bg-red-800 text-white hover:bg-red-800/90',
}

const sizes = {
  sm: 'h-11 px-3 text-sm sm:h-8',
  md: 'h-11 px-4 text-sm sm:h-9',
}

export interface ButtonLook {
  variant?: keyof typeof variants
  size?: keyof typeof sizes
  className?: string
}

export function buttonClass({ variant = 'secondary', size = 'md', className = '' }: ButtonLook): string {
  return `inline-flex shrink-0 items-center justify-center gap-2 rounded-lg font-medium whitespace-nowrap transition-colors select-none disabled:cursor-not-allowed disabled:opacity-50 aria-disabled:cursor-not-allowed aria-disabled:opacity-50 ${variants[variant]} ${sizes[size]} ${className}`
}

export const iconButtonClass = 'inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-lg text-gray-900 transition-colors hover:bg-gray-alpha-200 hover:text-gray-1000 disabled:pointer-events-none disabled:opacity-50 aria-busy:cursor-progress aria-busy:opacity-50 sm:h-8 sm:w-8'
