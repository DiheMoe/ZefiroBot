import type { ReactNode } from 'react'

interface IconProps {
  className?: string
}

interface Frame {
  size?: number
  box?: number
  fill?: string
}

function icon(shape: ReactNode, { size = 16, box = 16, fill = 'none' }: Frame = {}) {
  return function Icon({ className }: IconProps) {
    return (
      <svg width={size} height={size} viewBox={`0 0 ${box} ${box}`} fill={fill} className={className} aria-hidden="true">
        {shape}
      </svg>
    )
  }
}

export const DashboardIcon = icon(
  <>
    <rect x="2" y="2" width="5" height="5" rx="1" stroke="currentColor" strokeWidth="1.5" />
    <rect x="9" y="2" width="5" height="5" rx="1" stroke="currentColor" strokeWidth="1.5" />
    <rect x="2" y="9" width="5" height="5" rx="1" stroke="currentColor" strokeWidth="1.5" />
    <rect x="9" y="9" width="5" height="5" rx="1" stroke="currentColor" strokeWidth="1.5" />
  </>,
)

export const WorkspacesIcon = icon(
  <>
    <path d="M4 2.75H12C12.69 2.75 13.25 3.31 13.25 4V10C13.25 10.69 12.69 11.25 12 11.25H7.5L4.75 13.5V11.25H4C3.31 11.25 2.75 10.69 2.75 10V4C2.75 3.31 3.31 2.75 4 2.75Z" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
    <path d="M5.5 6H10.5M5.5 8.5H8.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const MemoriesIcon = icon(<path d="M4.5 2.5H11.5C11.78 2.5 12 2.72 12 3V13.5L8 11L4 13.5V3C4 2.72 4.22 2.5 4.5 2.5Z" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />)

export const MeIcon = icon(
  <>
    <circle cx="8" cy="5" r="3" stroke="currentColor" strokeWidth="1.5" />
    <path d="M2 14C2 11.2386 4.23858 9 7 9H9C11.7614 9 14 11.2386 14 14" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const PluginsIcon = icon(
  <>
    <path d="M8 2L2 5V11L8 14L14 11V5L8 2Z" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
    <path d="M2 5L8 8L14 5" stroke="currentColor" strokeWidth="1.5" />
    <path d="M8 8V14" stroke="currentColor" strokeWidth="1.5" />
  </>,
)

export const MonitorIcon = icon(
  <>
    <rect x="2" y="2.75" width="12" height="8.5" rx="1.5" stroke="currentColor" strokeWidth="1.5" />
    <path d="M6 13.5H10M8 11.25V13.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const LogoutIcon = icon(
  <>
    <path d="M10 12L14 8L10 4" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    <path d="M14 8H6" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    <path d="M6 14H3C2.73478 14 2.48043 13.8946 2.29289 13.7071C2.10536 13.5196 2 13.2652 2 13V3C2 2.73478 2.10536 2.48043 2.29289 2.29289C2.48043 2.10536 2.73478 2 3 2H6" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
  </>,
)

export const SunIcon = icon(
  <>
    <circle cx="8" cy="8" r="3" stroke="currentColor" strokeWidth="1.5" />
    <path d="M8 1V2M8 14V15M1 8H2M14 8H15M3.05 3.05L3.76 3.76M12.24 12.24L12.95 12.95M3.05 12.95L3.76 12.24M12.24 3.76L12.95 3.05" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const MoonIcon = icon(<path d="M13.5 8.5C13.5 11.5376 11.0376 14 8 14C4.96243 14 2.5 11.5376 2.5 8.5C2.5 5.46243 4.96243 3 8 3C8.5 3 9 3.07 9.47 3.2C9.05 3.78 8.81 4.47 8.81 5.23C8.81 7.14 10.36 8.69 12.27 8.69C12.63 8.69 12.98 8.63 13.3 8.5C13.41 8.5 13.46 8.5 13.5 8.5Z" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />)

export const CloseIcon = icon(<path d="M5 5L15 15M5 15L15 5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />, { size: 20, box: 20 })

export const CopyIcon = icon(
  <>
    <rect x="2" y="2" width="9" height="9" rx="1.5" stroke="currentColor" strokeWidth="1.5" />
    <path d="M6 6H13C13.5523 6 14 6.44772 14 7V13C14 13.5523 13.5523 14 13 14H7C6.44772 14 6 13.5523 6 13V6Z" stroke="currentColor" strokeWidth="1.5" />
  </>,
)

export const CheckIcon = icon(<path d="M3.5 8.5L6.5 11.5L12.5 5.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />)

export const CrossIcon = icon(<path d="M4 4L12 12M4 12L12 4" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />)

export const TrashIcon = icon(<path d="M2.75 4.5H13.25M6.25 4.5V3H9.75V4.5M4.25 4.5L4.8 12.6C4.84 13.12 5.27 13.5 5.79 13.5H10.21C10.73 13.5 11.16 13.12 11.2 12.6L11.75 4.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />)

export const MoreIcon = icon(
  <>
    <circle cx="3.5" cy="8" r="1.25" />
    <circle cx="8" cy="8" r="1.25" />
    <circle cx="12.5" cy="8" r="1.25" />
  </>,
  { fill: 'currentColor' },
)

export const ChevronDownIcon = icon(<path d="M4 6L8 10L12 6" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />)

export const MenuIcon = icon(<path d="M2 4.5H14M2 11.5H14" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />)

export const ChevronRightIcon = icon(<path d="M6 4L10 8L6 12" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />)

export const AlertCircleIcon = icon(
  <>
    <circle cx="8" cy="8" r="6" stroke="currentColor" strokeWidth="1.5" />
    <path d="M8 5V8.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    <circle cx="8" cy="11" r="0.5" fill="currentColor" stroke="currentColor" />
  </>,
)

export const LogoIcon = icon(<path d="M8 1L15 8L8 15L1 8L8 1Z" />, { fill: 'currentColor' })

export const UsageIcon = icon(
  <>
    <path d="M2.75 13.25H13.25" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    <path d="M4.5 10.5V8M8 10.5V4.5M11.5 10.5V6.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const ModelsIcon = icon(
  <>
    <rect x="4" y="4" width="8" height="8" rx="1.5" stroke="currentColor" strokeWidth="1.5" />
    <path d="M6.5 1.75V4M9.5 1.75V4M6.5 12V14.25M9.5 12V14.25M1.75 6.5H4M1.75 9.5H4M12 6.5H14.25M12 9.5H14.25" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const BotSettingsIcon = icon(
  <>
    <path d="M7 3.5L8.2 6.8L11.5 8L8.2 9.2L7 12.5L5.8 9.2L2.5 8L5.8 6.8L7 3.5Z" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
    <path d="M12.5 1.75V4.75M11 3.25H14" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const TasksIcon = icon(
  <>
    <path d="M2.5 4L3.75 5.25L6 3M2.5 8.75L3.75 10L6 7.75" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    <path d="M8 4.25H13.5M8 9H13.5M2.75 13H13.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const UsersIcon = icon(
  <>
    <circle cx="6" cy="5" r="2.5" stroke="currentColor" strokeWidth="1.5" />
    <path d="M10 14V12.5C10 11.12 8.88 10 7.5 10H4.5C3.12 10 2 11.12 2 12.5V14" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    <circle cx="12" cy="5" r="2.5" stroke="currentColor" strokeWidth="1.5" />
    <path d="M14 14V12.5C14 11.12 12.88 10 11.5 10H10.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)

export const SearchIcon = icon(
  <>
    <path d="M7.33 12.67C10.28 12.67 12.67 10.28 12.67 7.33C12.67 4.39 10.28 2 7.33 2C4.39 2 2 4.39 2 7.33C2 10.28 4.39 12.67 7.33 12.67Z" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    <path d="M14 14L11 11" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
  </>,
)

export const SkillsIcon = icon(
  <>
    <path d="M3.25 3C3.25 2.59 3.59 2.25 4 2.25H12C12.41 2.25 12.75 2.59 12.75 3V13C12.75 13.41 12.41 13.75 12 13.75H4C3.59 13.75 3.25 13.41 3.25 13V3Z" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
    <path d="M5.75 5.5H10.25M5.75 8H10.25M5.75 10.5H8.25" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
  </>,
)
