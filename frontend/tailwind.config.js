import type { Config } from 'tailwindcss'

export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      colors: {
        bg: 'rgb(var(--c-bg) / <alpha-value>)',
        'bg-2': 'rgb(var(--c-bg-2) / <alpha-value>)',
        panel: 'rgb(var(--c-panel) / <alpha-value>)',
        border: 'rgb(var(--c-border) / <alpha-value>)',
        brand: { DEFAULT: 'rgb(var(--c-brand) / <alpha-value>)', 2: 'rgb(var(--c-brand-2) / <alpha-value>)' },
        healthy: 'rgb(var(--c-healthy) / <alpha-value>)',
        warn: 'rgb(var(--c-warn) / <alpha-value>)',
        critical: 'rgb(var(--c-critical) / <alpha-value>)',
        info: 'rgb(var(--c-info) / <alpha-value>)',
        fg: 'rgb(var(--c-fg) / <alpha-value>)',
        muted: 'rgb(var(--c-muted) / <alpha-value>)',
      },
      fontFamily: {
        sans: ['Inter', 'system-ui', 'sans-serif'],
        mono: ['JetBrains Mono', 'ui-monospace', 'monospace'],
      },
      borderRadius: {
        DEFAULT: '4px',
        lg: '6px',
      },
      keyframes: {
        pulseDot: { '0%,100%': { opacity: '1' }, '50%': { opacity: '0.35' } },
      },
      animation: {
        'pulse-dot': 'pulseDot 1.6s ease-in-out infinite',
      },
    },
  },
  plugins: [],
} satisfies Config
