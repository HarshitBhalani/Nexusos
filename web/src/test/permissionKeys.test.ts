// Guards against the web gating screens on permission keys the server never
// grants. Every three-part dotted literal in src must exist in the server
// catalogue (server/internal/permissions/catalogue.go).
import catalogueSource from '../../../server/internal/permissions/catalogue.go?raw';

// Dotted literals that are not permission keys (e.g. localStorage keys).
const NON_PERMISSION_KEYS = new Set(['nx.pos.branch', 'nx.pos.paper']);

const KEY_PATTERN = /['"`]([a-z_]+\.[a-z_]+\.[a-z_]+)['"`]/g;

function keysIn(source: string): string[] {
  return Array.from(source.matchAll(KEY_PATTERN), (m) => m[1] ?? '');
}

describe('permission keys', () => {
  it('only uses keys that exist in the server catalogue', () => {
    const serverKeys = new Set(keysIn(catalogueSource));
    expect(serverKeys.size).toBeGreaterThan(20);

    const sources = import.meta.glob<string>(['/src/**/*.{ts,tsx}', '!/src/**/*.test.{ts,tsx}'], {
      query: '?raw',
      import: 'default',
      eager: true,
    });

    expect(Object.keys(sources).length).toBeGreaterThan(50);

    const unknown: string[] = [];
    for (const [file, source] of Object.entries(sources)) {
      for (const key of keysIn(source)) {
        if (!serverKeys.has(key) && !NON_PERMISSION_KEYS.has(key)) unknown.push(`${file}: ${key}`);
      }
    }
    expect(unknown).toEqual([]);
  });
});
