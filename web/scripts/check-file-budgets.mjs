import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'

const web = join(import.meta.dirname, '..')
const src = join(web, 'src')

for (const file of readdirSync(src, { recursive: true, withFileTypes: true })) {
  if (!file.isFile()) continue

  const css = file.name.endsWith('.css')
  if (!css && (!/\.tsx?$/.test(file.name) || file.name.includes('.test.'))) continue

  const limit = css ? 1200 : 900
  const path = join(file.parentPath, file.name)
  const lines = readFileSync(path, 'utf8').split(/\r\n?|\n/)
  if (lines.at(-1) === '') lines.pop()
  if (lines.length > limit) {
    console.error(`${relative(web, path)} has ${lines.length} lines (limit ${limit})`)
    process.exitCode = 1
  }
}
