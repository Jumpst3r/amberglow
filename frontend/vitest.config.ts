import { defineConfig, mergeConfig } from 'vitest/config'
import viteConfig from './vite.config.ts'

/**
 * Tests that cannot run in a vm context: these replace or need globals a
 * context fixes or lacks (jsdom's `location`, Node's `crypto.subtle`).
 */
const NEEDS_OWN_PROCESS = ['src/addins/manifest.test.ts', 'src/lib/signOut.test.ts']

/**
 * Each test file still gets globals and modules of its own, but from a new vm
 * context in a running worker rather than a new process: starting a process
 * and loading jsdom for every file took longer than the tests themselves.
 */
export default mergeConfig(viteConfig, defineConfig({
  test: {
    // A finished context's memory is not all given back, so a worker past this
    // size is replaced by a new one. Only read here, not from a project.
    vmMemoryLimit: '400MB',
    projects: [
      {
        extends: true,
        test: {
          name: 'vm',
          pool: 'vmForks',
          exclude: ['**/node_modules/**', '**/.git/**', ...NEEDS_OWN_PROCESS],
        },
      },
      {
        extends: true,
        test: { name: 'process', pool: 'forks', include: NEEDS_OWN_PROCESS },
      },
    ],
  },
}))
