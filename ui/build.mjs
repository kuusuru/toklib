// One-shot build: React/Tailwind/Radix hub -> content-hashed static assets embedded by Go.
// The Go server's shellVersion hashes the output names/content, so every UI edit gets a new
// /static/hub.js?v=<hash> URL and a new service-worker cache name automatically.
import { build } from 'esbuild';
import { createHash } from 'node:crypto';
import { readFileSync, rmSync, writeFileSync, mkdirSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const outDir = join(here, '..', 'src', 'web', 'hub');
rmSync(outDir, { recursive: true, force: true });
mkdirSync(outDir, { recursive: true });

// 1. Tailwind CSS from src/styles.css
execFileSync(join(here, 'node_modules', '.bin', 'tailwindcss'), ['-c', join(here, 'tailwind.config.js'), '-i', join(here, 'src', 'styles.css'), '-o', join(outDir, 'hub.css'), '--minify'], { cwd: here, stdio: 'inherit' });

// 2. JS bundle (React + app), split so on-demand UI (the search dialog) is a separate
// content-hashed chunk instead of first-paint bytes. The entry keeps the name hub.js.
const jsOut = join(outDir, 'hub.js');
await build({
  entryPoints: [{ in: join(here, 'src', 'app.js'), out: 'hub' }],
  bundle: true,
  minify: true,
  format: 'esm',
  target: ['es2020'],
  jsx: 'automatic',
  loader: { '.js': 'jsx' },
  define: { 'process.env.NODE_ENV': '"production"' },
  outdir: outDir,
  entryNames: '[name]',
  chunkNames: 'chunk-[hash]',
  splitting: true,
  logLevel: 'warning',
});

const hash = (p) => createHash('sha256').update(readFileSync(p)).digest('hex').slice(0, 12);
const css = hash(join(outDir, 'hub.css'));
const js = hash(jsOut);
const manifest = { built_at: new Date().toISOString(), css, js, css_file: 'hub.css', js_file: 'hub.js' };
writeFileSync(join(outDir, 'build-manifest.json'), JSON.stringify(manifest, null, 2) + '\n');
console.log('hub assets built:', JSON.stringify({ css, js }));
