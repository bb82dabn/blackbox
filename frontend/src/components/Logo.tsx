export function Logo({ size = 28, className }: { size?: number; className?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 64 64" fill="none" xmlns="http://www.w3.org/2000/svg" className={className} aria-label="BlackBox">
      <defs>
        <linearGradient id="bb-logo-g" x1="10" y1="8" x2="54" y2="58" gradientUnits="userSpaceOnUse">
          <stop stopColor="#FF983D" />
          <stop offset="1" stopColor="#FF6B21" />
        </linearGradient>
      </defs>
      <rect x="6" y="7" width="52" height="50" rx="9" fill="#151C25" stroke="url(#bb-logo-g)" strokeWidth="2.5" />
      <rect x="12" y="13" width="40" height="10" rx="3" fill="url(#bb-logo-g)" opacity="0.95" />
      <circle cx="17.5" cy="18" r="1.8" fill="#090C10" />
      <circle cx="23.5" cy="18" r="1.8" fill="#090C10" />
      <circle cx="29.5" cy="18" r="1.8" fill="#090C10" />
      <path d="M14 39 L20 39 L23.5 31 L27 45 L31 26 L35 43 L38.5 35 L42 39 L50 39" stroke="#FF6B21" strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round" />
      <line x1="17" y1="50" x2="47" y2="50" stroke="#F3F4F6" strokeWidth="1.6" strokeLinecap="round" opacity="0.45" />
      <line x1="32" y1="47.5" x2="32" y2="52.5" stroke="#FF983D" strokeWidth="2" strokeLinecap="round" />
    </svg>
  )
}
