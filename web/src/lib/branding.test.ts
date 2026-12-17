import { describe, expect, it } from 'vitest';
import { contrastRatio, foregroundFor, parseHex, safeLogoUrl } from './branding';
import { buildUrl } from './api';
import { parseHash, routeHref } from './router';

describe('branding', () => {
  it('parses hex', () => {
    expect(parseHex('#fff')).toEqual([255, 255, 255]);
    expect(parseHex('0a0B0c')).toEqual([10, 11, 12]);
    expect(parseHex('red')).toBeNull();
    expect(parseHex('#12345')).toBeNull();
  });
  it('chooses readable foreground', () => {
    expect(foregroundFor('#1d4ed8')).toBe('#ffffff');
    expect(foregroundFor('#fde047')).toBe('#0a0a0a');
    expect(foregroundFor('nope')).toBeNull();
    expect(contrastRatio([0, 0, 0], [255, 255, 255])).toBeCloseTo(21, 0);
  });
  it('only allows https or relative logos', () => {
    expect(safeLogoUrl('https://cdn.example/logo.png')).toBe('https://cdn.example/logo.png');
    expect(safeLogoUrl('/logo.svg')).toBe('/logo.svg');
    expect(safeLogoUrl('//evil/logo')).toBeNull();
    expect(safeLogoUrl('javascript:alert(1)')).toBeNull();
    expect(safeLogoUrl('http://x/logo.png')).toBeNull();
  });
});

describe('api url + router', () => {
  it('buildUrl drops empty params', () => {
    expect(buildUrl('/v1/incidents', { state: 'open', site: '' })).toBe('/v1/incidents?state=open');
    expect(buildUrl('/v1/x')).toBe('/v1/x');
  });
  it('parses hash routes', () => {
    expect(parseHash('#/sites')).toEqual({ portal: 'company', view: 'sites' });
    expect(parseHash('#/admin/companies')).toEqual({ portal: 'admin', view: 'companies' });
    expect(parseHash('')).toEqual({ portal: 'company', view: '' });
    expect(routeHref({ portal: 'admin', view: 'audit' })).toBe('#/admin/audit');
  });
});
