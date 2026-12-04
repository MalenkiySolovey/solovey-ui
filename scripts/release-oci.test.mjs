import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import { createRequire } from 'node:module'
import os from 'node:os'
import test from 'node:test'
import { releaseOCIIdentity, releaseOCIFlavor } from './release-oci.mjs'
import { readSourceProjection } from './source-references.mjs'

const revision = '9555471a21b9b87323c726cb61c2f113b572d83d'
import {frontendFixtureDirectory} from './frontend-source.mjs'
import path from 'node:path'
const require = createRequire(path.join(await frontendFixtureDirectory(),'package.json'))
const YAML = require('yaml')
const { product } = readSourceProjection()
const run = (args, env = {}) => spawnSync(process.execPath, ['scripts/release-oci.mjs', ...args], {
  encoding: 'utf8', env: { ...process.env, GITHUB_ACTIONS: 'false', ...env },
})
const workflow = YAML.parse(fs.readFileSync('.github/workflows/docker.yml', 'utf8'))
const runGate = (step, env) => spawnSync('bash', ['--noprofile', '--norc', '-eo', 'pipefail', '-c', step.run], {
  encoding: 'utf8', env: { ...process.env, ...env },
})

test('OCI version and revision bind the exact release and source, including prereleases', () => {
  for (const version of ['2026.4.1', '2026.4.17', '2026.4.2-rc.1']) {
    assert.deepEqual(releaseOCIIdentity(`v${version}`, version, revision), {
      version: `v${version}`, commit: revision, source: product.web,
    })
  }
  const sourceVersion = fs.readFileSync('config/identity/version', 'utf8').trim()
  const cli = run([`v${sourceVersion}`, revision])
  assert.equal(cli.status, 0, cli.stderr)
  assert.equal(cli.stdout, `version=v${sourceVersion}\ncommit=${revision}\nsource=${product.web}\n`)
})

test('missing, malformed or mismatching identities fail before image generation', () => {
  for (const tag of [undefined, '', '2026.4.1', 'v2026.4.0', 'v2026.4.1\nother=value']) {
    assert.throws(() => releaseOCIIdentity(tag, '2026.4.1', revision), /valid source version/)
  }
  for (const version of [undefined, '', 'v2026.4.1', '2026.04.1', '2026.4', '2026.4.1+build', '2026.4.1-RC.1', '2026.4.1-rc.01']) {
    assert.throws(() => releaseOCIIdentity(`v${version}`, version, revision), /valid source version/)
  }
  for (const commit of [undefined, '', revision.slice(0, 12), revision.toUpperCase(), `${revision}\nother=value`]) {
    assert.throws(() => releaseOCIIdentity('v2026.4.1', '2026.4.1', commit), /exact source commit/)
  }
  const cli = run([])
  assert.notEqual(cli.status, 0)
  assert.equal(cli.stdout, '')
})

test('explicit OCI flavors are pinned and cannot replace Official image names', () => {
  assert.deepEqual(releaseOCIFlavor(), { provider: 'sing-box', artifact_suffix: '' })
  assert.deepEqual(releaseOCIFlavor('shtorm-extended'), { provider: 'shtorm-extended', artifact_suffix: '-shtorm-extended' })
  for (const provider of ['', 'unknown', '../go.extended.mod', 'sing-box\nnext=value']) assert.throws(() => releaseOCIFlavor(provider))
  const version = fs.readFileSync('config/identity/version', 'utf8').trim()
  const cli = run([`v${version}`, revision, 'shtorm-extended'])
  assert.equal(cli.status, 0, cli.stderr)
  assert.ok(cli.stdout.endsWith('provider=shtorm-extended\nartifact_suffix=-shtorm-extended\n'))
})

test('OCI workflow refuses a mismatched repository or image before emitting release outputs', () => {
  const version = fs.readFileSync('config/identity/version', 'utf8').trim()
  const args = [`v${version}`, revision, 'shtorm-extended']
  const env = { GITHUB_ACTIONS: 'true', GITHUB_REPOSITORY_ID: '1267393624', GITHUB_REPOSITORY: product.repository, IMAGE_NAME: product.image, PREFLIGHT_ONLY: 'false' }
  const canonical = run(args, env)
  assert.equal(canonical.status, 0, canonical.stderr)
  assert.ok(canonical.stdout.includes(`image=${product.image}\n`))
  const previousRepository = product.repository.replace(/^[^/]+\//, 'previous-owner/')
  const beforeTransfer = { GITHUB_REPOSITORY: previousRepository, IMAGE_NAME: `ghcr.io/${previousRepository}` }
  const preflight = run(args, { ...env, ...beforeTransfer, PREFLIGHT_ONLY: 'true' })
  assert.equal(preflight.status, 0, preflight.stderr)
  assert.equal(preflight.stdout, canonical.stdout)
  for (const mismatch of [beforeTransfer,
    { ...beforeTransfer, PREFLIGHT_ONLY: 'true', GITHUB_REPOSITORY_ID: '987' },
    { GITHUB_REPOSITORY_ID: '987' }, { PREFLIGHT_ONLY: 'true', IMAGE_NAME: 'ghcr.io/unrelated/solovey-ui' }, { IMAGE_NAME: '' }]) {
    const cli = run(args, { ...env, ...mismatch })
    assert.equal(cli.status, 1, cli.stderr)
    assert.match(cli.stderr, /differs from the pinned Product projection/)
    assert.equal(cli.stdout, '')
  }
})

test('reusable Docker publication accepts the exact tag-resolved SHA on dispatch and tag pushes', t => {
  const commit = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
  const tag = `v${fs.readFileSync('config/identity/version', 'utf8').trim()}`
  const step = workflow.jobs.build.steps.find(step => step.id === 'source')
  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'release-oci-gate-'))
  const outputPath = path.join(scratch, 'github-output')
  t.after(() => { fs.rmSync(outputPath, { force: true }); fs.rmdirSync(scratch) })
  const env = {
    GITHUB_ACTIONS: 'true', GITHUB_REPOSITORY_ID: '1267393624', GITHUB_REPOSITORY: product.repository,
    IMAGE_NAME: product.image, GITHUB_OUTPUT: outputPath, CORE_PROVIDER: 'sing-box',
    RELEASE_TAG_INPUT: tag, GITHUB_EVENT_NAME: 'workflow_dispatch', PREFLIGHT_ONLY: 'false', SOURCE_COMMIT: commit,
  }
  const runSource = overrides => {
    fs.writeFileSync(outputPath, '')
    const result = runGate(step, { ...env, ...overrides })
    return { ...result, output: fs.readFileSync(outputPath, 'utf8') }
  }
  for (const event of ['workflow_dispatch', 'push']) {
    const result = runSource({ GITHUB_EVENT_NAME: event })
    assert.equal(result.status, 0, `${event}: ${result.error ?? result.stderr}`)
    assert.ok(result.output.split(/\r?\n/).includes(`commit=${commit}`))
    assert.ok(result.output.split(/\r?\n/).includes(`image=${product.image}`))
  }
  for (const sourceCommit of ['', commit.slice(0, -1), '0'.repeat(40)]) {
    const result = runSource({ SOURCE_COMMIT: sourceCommit })
    assert.equal(result.status, 1, result.stderr)
    assert.match(result.stderr, /source_commit must match the exact checked-out commit/)
    assert.equal(result.output, '')
  }
  const preflight = runSource({ PREFLIGHT_ONLY: 'true', SOURCE_COMMIT: '' })
  assert.equal(preflight.status, 0, preflight.stderr)
})

test('only the canonical release workflow may call the publishing Docker path', () => {
  const step = workflow.jobs['publication-authority'].steps[0]
  const env = { GITHUB_REPOSITORY: product.repository, PREFLIGHT_ONLY: 'false' }
  for (const ref of ['refs/heads/main', 'refs/tags/v2026.6.1']) {
    const result = runGate(step, { ...env, GITHUB_WORKFLOW_REF: `${product.repository}/.github/workflows/release.yml@${ref}` })
    assert.equal(result.status, 0, `${ref}: ${result.error ?? result.stderr}`)
  }
  const standalone = { ...env, GITHUB_WORKFLOW_REF: `${product.repository}/.github/workflows/docker.yml@refs/heads/main` }
  const denied = runGate(step, standalone)
  assert.equal(denied.status, 1, denied.stderr)
  assert.match(denied.stderr, /Docker publication belongs to release.yml/)
  assert.equal(runGate(step, { ...standalone, PREFLIGHT_ONLY: 'true' }).status, 0)
})

test('both platform producers and the final multiarch index consume the same validated identity', () => {
  assert.equal(workflow.env.IMAGE_NAME, 'ghcr.io/${{ github.repository }}')
  const expected = {
    version: '${{ steps.source.outputs.version }}',
    revision: '${{ steps.source.outputs.commit }}',
    source: '${{ steps.source.outputs.source }}',
  }
  assert.deepEqual(workflow.jobs.build.strategy.matrix.include.map(row => row.platform), ['linux/amd64', 'linux/arm64'])
  for (const job of [workflow.jobs.build, workflow.jobs.publish]) {
    const identity = job.steps.find(step => step.id === 'source')
    assert.ok(identity.run.includes('node scripts/release-oci.mjs "$RELEASE_TAG_INPUT" "$(git rev-parse HEAD)" "$CORE_PROVIDER"'))
  }
  for (const step of workflow.jobs.build.steps.filter(step => step.uses?.startsWith('docker/build-push-action@'))) {
    for (const [key, value] of Object.entries(expected)) {
      assert.ok(step.with.labels.split('\n').includes(`org.opencontainers.image.${key}=${value}`))
      assert.ok(step.with.annotations.split('\n').includes(`index,manifest:org.opencontainers.image.${key}=${value}`))
    }
    assert.equal(step.with.sbom, true)
    assert.equal(step.with.provenance, 'mode=max')
    assert.ok(step.with['build-args'].includes('CORE_PROVIDER=${{ steps.source.outputs.provider }}'))
    assert.ok(step.with.labels.includes('io.solovey.core-provider=${{ steps.source.outputs.provider }}'))
    assert.ok(step.with.tags.startsWith('${{ steps.source.outputs.image }}'))
  }
  const preflight = workflow.jobs.build.steps.find(step => step.id === 'preflight')
  const publish = workflow.jobs.build.steps.find(step => step.id === 'build')
  assert.equal(preflight.if, 'inputs.preflight_only == true')
  assert.equal(preflight.with.push, false)
  assert.equal(publish.if, 'inputs.preflight_only == false')
  assert.equal(workflow.jobs.publish.if, 'inputs.preflight_only == false')
  const manifest = workflow.jobs.publish.steps.find(step => step.name === 'Create and push multi-platform manifest').run
  assert.ok(manifest.includes('${{ steps.source.outputs.image }}'))
  assert.ok(manifest.includes('complete amd64/arm64 image digests are required'))
  assert.ok(manifest.includes('$DIGESTS'))
  for (const [key, value] of Object.entries(expected)) assert.ok(manifest.includes(`--annotation "index:org.opencontainers.image.${key}=${value}"`))
  assert.ok(manifest.includes('CHANNEL=latest'))
  assert.ok(manifest.includes('${CHANNEL}${{ steps.source.outputs.artifact_suffix }}'))
  assert.equal(workflow.on.workflow_call.inputs.core_provider.default, 'sing-box')
  assert.equal(workflow.on.workflow_dispatch.inputs.core_provider.default, 'sing-box')
  assert.ok(workflow.jobs.build.steps.find(step => step.id === 'source').run.includes('source_commit must match the exact checked-out commit'))
})
