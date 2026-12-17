/** Parse #rgb or #rrggbb into [r,g,b] 0..255, or null. */
export function parseHex(hex: string | undefined | null): [number, number, number] | null {
  if (!hex) return null;
  const m = /^#?([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(hex.trim());
  if (!m || !m[1]) return null;
  let h = m[1];
  if (h.length === 3) h = h.split('').map((c) => c + c).join('');
  const n = parseInt(h, 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

function channel(c: number): number {
  const s = c / 255;
  return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
}

export function relativeLuminance([r, g, b]: [number, number, number]): number {
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
}

export function contrastRatio(a: [number, number, number], b: [number, number, number]): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** Pick white or near-black text for a brand color, whichever has more contrast. */
export function foregroundFor(hex: string): '#ffffff' | '#0a0a0a' | null {
  const rgb = parseHex(hex);
  if (!rgb) return null;
  return contrastRatio(rgb, [255, 255, 255]) >= contrastRatio(rgb, [10, 10, 10]) ? '#ffffff' : '#0a0a0a';
}

/** Only https: or same-origin relative logo URLs are rendered. */
export function safeLogoUrl(url: string | undefined | null): string | null {
  if (!url) return null;
  const u = url.trim();
  if (u.startsWith('/') && !u.startsWith('//')) return u;
  try {
    return new URL(u).protocol === 'https:' ? u : null;
  } catch {
    return null;
  }
}

/** Apply brand color as CSS variables on the document root. Invalid → reset. */
export function applyBranding(primary: string | undefined | null, root: HTMLElement = document.documentElement): void {
  const rgb = parseHex(primary ?? '');
  const fg = primary ? foregroundFor(primary) : null;
  if (rgb && fg) {
    root.style.setProperty('--brand', `rgb(${rgb.join(' ')})`);
    root.style.setProperty('--brand-foreground', fg);
  } else {
    root.style.removeProperty('--brand');
    root.style.removeProperty('--brand-foreground');
  }
}
