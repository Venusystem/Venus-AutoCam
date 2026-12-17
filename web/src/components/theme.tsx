import { useSyncExternalStore } from 'react';
import { Moon, Sun } from 'lucide-react';
import { Button } from './ui/button';

const KEY = 'vg-theme';
const subs = new Set<() => void>();

export function initTheme() {
  let t: string | null = null;
  try {
    t = localStorage.getItem(KEY);
  } catch {
    /* storage unavailable */
  }
  const dark = t ? t === 'dark' : window.matchMedia?.('(prefers-color-scheme: dark)').matches;
  document.documentElement.classList.toggle('dark', !!dark);
}

function isDark() {
  return document.documentElement.classList.contains('dark');
}

export function ThemeToggle() {
  const dark = useSyncExternalStore(
    (cb) => {
      subs.add(cb);
      return () => subs.delete(cb);
    },
    isDark,
  );
  const toggle = () => {
    const next = !isDark();
    document.documentElement.classList.toggle('dark', next);
    try {
      localStorage.setItem(KEY, next ? 'dark' : 'light');
    } catch {
      /* ignore */
    }
    subs.forEach((f) => f());
  };
  return (
    <Button variant="ghost" size="icon" onClick={toggle} aria-label={dark ? 'Switch to light theme' : 'Switch to dark theme'}>
      {dark ? <Sun /> : <Moon />}
    </Button>
  );
}
