import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { resolveBuildPlan } from './core-provider-build.mjs'
import { createSourceFingerprint, materializeSource, verifySourceFingerprint } from './openwrt-package-source-fingerprint.mjs'
import { readSourceProjection, sourceProjectionPath, validateSourceProjection } from './source-references.mjs'

const root = new URL('../', import.meta.url)
const pin = JSON.parse(fs.readFileSync(new URL(sourceProjectionPath, root), 'utf8'))
const loader = 'scripts/source-references.mjs'
const pins = 'core/provider/pins.json'
const seal = references => {
  const payload = { version: pin.version, references }
  return { ...payload, registryProjectionSHA256: createHash('sha256').update(JSON.stringify(payload)).digest('hex') }
}

function fixture(t) {
  const parent = fs.realpathSync.native(os.tmpdir())
  const directory = fs.mkdtempSync(path.join(parent, 'solovey-source-references-'))
  t.after(() => {
    const actual = fs.realpathSync.native(directory)
    assert.equal(path.dirname(actual), parent)
    assert.ok(path.basename(actual).startsWith('solovey-source-references-'))
    fs.rmSync(actual, { recursive: true, force: true })
  })
  for (const file of [sourceProjectionPath, loader, pins]) {
    const destination = path.join(directory, 'source', file)
    fs.mkdirSync(path.dirname(destination), { recursive: true })
    fs.copyFileSync(new URL(file, root), destination)
  }
  return { source: path.join(directory, 'source'), snapshot: path.join(directory, 'snapshot') }
}

test('local pin rejects drift, unsafe endpoints and confusion between copies and upstreams', () => {
  const { core, product } = readSourceProjection()
  assert.equal(core['official-core'].module, 'github.com/sagernet/sing-box')
  assert.equal(core['extended-core'].module, core['official-core'].module)
  assert.notEqual(core['extended-core'].fetchModule, core['official-core'].fetchModule)
  assert.equal(product.image, `ghcr.io/${product.repository.toLowerCase()}`)

  const references = { ...pin.references, 'product.web': 'https://github.com/Unexpected/solovey-ui' }
  assert.throws(() => validateSourceProjection({ ...pin, references }), /digest drift/)
  for (const [override, error] of [
    [{ 'product.web': 'https://elsewhere.invalid/Owner/solovey-ui' }, /canonical GitHub/],
    [{ 'product.web': 'https://github.com/Owner/solovey-ui\nextra=value' }, /canonical GitHub/],
    [{ 'product.image': 'ghcr.io/unrelated/solovey-ui' }, /does not match/],
    [{ 'official-core.fetchModule': core['official-core'].module }, /fetch path differs/],
    [{ 'official-core.module': core['official-core'].fetchModule }, /not upstream authorities/],
    [{ 'official-core.web': core['extended-core'].web, 'official-core.fetchModule': core['extended-core'].fetchModule }, /repeated Core copy/],
  ]) assert.throws(() => validateSourceProjection(seal({ ...pin.references, ...override })), error)
})

test('an owner change is rejected against unchanged accepted build pins in both graphs', t => {
  const { source } = fixture(t)
  const references = Object.fromEntries(Object.entries(pin.references).map(([key, value]) => {
    if (!/\.(?:web|fetchModule|image)$/.test(key)) return [key, value]
    const owner = key.endsWith('.image') ? 'examplenewowner' : 'ExampleNewOwner'
    return [key, value.replace(/(github\.com|ghcr\.io)\/[^/]+\//, `$1/${owner}/`)]
  }))
  fs.writeFileSync(path.join(source, sourceProjectionPath), JSON.stringify(seal(references)))
  const { core, product } = readSourceProjection(source)
  assert.equal(product.image, 'ghcr.io/examplenewowner/solovey-ui')
  assert.equal(core['extended-core'].module, pin.references['extended-core.module'])
  assert.equal(core['extended-core'].upstream, pin.references['extended-core.upstream'])
  // Do not rewrite module paths or sums to simulate a successful new-owner build.
  for (const provider of ['sing-box', 'shtorm-extended']) {
    assert.throws(() => resolveBuildPlan({ provider, repoRoot: source }), /Provider source addresses differ/)
  }
})

test('the OpenWrt snapshot materializes and fingerprints the projection and its loader', t => {
  const { source, snapshot } = fixture(t)
  const manifest = createSourceFingerprint(source, { target: { profile: 'fixture' } })
  materializeSource(source, snapshot)
  assert.deepEqual(readSourceProjection(snapshot), readSourceProjection(source))
  assert.ok([sourceProjectionPath, loader].every(file => manifest.source.inputs.some(input => input.path === file)))
  assert.equal(verifySourceFingerprint(manifest, snapshot), true)
  fs.appendFileSync(path.join(snapshot, sourceProjectionPath), ' ')
  assert.throws(() => verifySourceFingerprint(manifest, snapshot), /source input content mismatch/)
})
