import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export const sourceProjectionPath = '.github/solovey-sources.json'
const root = fileURLToPath(new URL('../', import.meta.url))
const coreIDs = ['extended-core', 'official-core', 'sing', 'sing-quic', 'sing-anytls']
const coreFields = ['fetchModule', 'module', 'upstream', 'web']
const componentIDs = ['blockcheck', 'fallback-html', 'import-xui', 'observability-extra', 'paid-subscriptions',
  'remote-outbound-subscriptions', 'server-protection', 'telegram', 'zapret']
const nativeIDs = ['backend', 'contracts', 'host', 'node', 'product', ...componentIDs.map(id => `component-${id}`)]
const fields = ['frontend.repository', 'product.image', 'product.web', ...nativeIDs.map(id => `${id}.module`),
  ...coreIDs.flatMap(id => coreFields.map(field => `${id}.${field}`))].sort()
const slug = '[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?/[A-Za-z0-9][A-Za-z0-9._-]{0,99}'
const githubWeb = new RegExp(`^https://github\\.com/(${slug})$`)
const githubModule = new RegExp(`^github\\.com/${slug}$`)

export function readSourceProjection(repoRoot = root) {
  return validateSourceProjection(JSON.parse(readFileSync(path.join(repoRoot, sourceProjectionPath), 'utf8')))
}

export function validateSourceProjection(projection) {
  assert.deepEqual(Object.keys(projection).sort(), ['references', 'registryProjectionSHA256', 'version'], 'unexpected source projection structure')
  const { version, references, registryProjectionSHA256 } = projection
  assert.equal(version, 1, 'unsupported source projection version')
  assert.deepEqual(Object.keys(references), fields, 'unexpected source projection fields')
  assert.equal(createHash('sha256').update(JSON.stringify({ version, references })).digest('hex'),
    registryProjectionSHA256, 'source registry projection digest drift')

  function repository(web, id) {
    const match = typeof web === 'string' && githubWeb.exec(web)
    assert.ok(match && !/\.git$/i.test(match[1]), `${id}: expected a canonical GitHub repository URL`)
    return match[1]
  }
  const copies = new Set()
  const authorities = new Set()
  const core = Object.fromEntries(coreIDs.map(id => {
    const values = Object.fromEntries(coreFields.map(field => [field, references[`${id}.${field}`]]))
    const copy = repository(values.web, id)
    const authority = repository(values.upstream, id)
    assert.equal(values.fetchModule, `github.com/${copy}`, `${id}: Core fetch path differs from copy URL`)
    assert.match(values.module, githubModule, `${id}: invalid upstream Go identity`)
    assert.ok(!copies.has(copy.toLowerCase()) && !authorities.has(authority.toLowerCase()), `${id}: repeated Core copy or upstream authority`)
    copies.add(copy.toLowerCase())
    authorities.add(authority.toLowerCase())
    return [id, values]
  }))
  for (const [id, values] of Object.entries(core)) {
    assert.ok(!copies.has(values.module.slice('github.com/'.length).toLowerCase()) &&
      !copies.has(repository(values.upstream, id).toLowerCase()), `${id}: managed copies are not upstream authorities`)
  }
  const web = references['product.web']
  const image = references['product.image']
  const productRepository = repository(web, 'product')
  assert.equal(image, `ghcr.io/${productRepository.toLowerCase()}`, 'Product image does not match its source repository')
  const frontend = { repository: references['frontend.repository'] }
  const frontendSlug = repository(`https://github.com/${frontend.repository}`, 'frontend').toLowerCase()
  assert.ok(!copies.has(frontendSlug) && !authorities.has(frontendSlug), 'Frontend cannot reuse a Core repository')
  const used = new Set([...copies, ...authorities, frontendSlug])
  const modules = Object.fromEntries(nativeIDs.map(id => {
    const module = references[`${id}.module`]
    assert.match(module, githubModule, `${id}: invalid first-party Go identity`)
    const slug = repository(`https://${module}`, id).toLowerCase()
    assert.ok(!used.has(slug), `${id}: repeated native source repository`)
    used.add(slug)
    return [id, module]
  }))
  assert.equal(modules.product, `github.com/${productRepository}`, 'Product module does not match its source repository')
  return { core, frontend, modules, product: { web, image, repository: productRepository } }
}
