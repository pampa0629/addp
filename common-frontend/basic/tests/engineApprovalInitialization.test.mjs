import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import test from 'node:test'
import { serializeEngineCatalogTarget, readNativeApprovalFacts, observeNativeApprovalBinding, approvedBoundaryFields } from '../src/utils/engineApprovalInitialization.mjs'

const target = { engine_id: '9007199254740993', version: 'v1', segments: [{ term: 'table', kind: 'table', name: 'a"b/中文' }] }
const binding = { item_fingerprint: 'a'.repeat(64), boundary_hash: 'b'.repeat(64), native_target: target }
test('direct grants reuse the same structured target serializer', () => {
  assert.match(serializeEngineCatalogTarget(target), /"engine_id":9007199254740993,/)
  const root = resolve(import.meta.dirname, '../../..')
  const grant = readFileSync(resolve(root, 'system/frontend/src/utils/independentGrant.js'), 'utf8')
  assert.match(grant, /serializeEngineCatalogTarget.*from '@common-ui'/)
  assert.doesNotMatch(grant, /Number\(.*engine_id/)
})
test('malformed IDs never serialize', () => {
  for (const id of [9007199254740993, '', '0', '01', '-1', '1e3', '9223372036854775808']) assert.throws(() => serializeEngineCatalogTarget({ ...target, engine_id: id }))
})
test('System retains one target and boundary implementation without an initializer', () => {
  const root = resolve(import.meta.dirname, '../../..')
  const panel = readFileSync(resolve(root, 'system/frontend/src/components/engines/EngineDataAuthorization.vue'), 'utf8')
  assert.match(panel, /ResourceTreePicker/)
  assert.match(panel, /readNativeApprovalFacts/)
  assert.doesNotMatch(panel, /serializeEngineApprovalInitialization|initializeApprovalRequirement|<el-tree\b|\/meta\//)
})
function boundaryPayload(target, binding) {
 const fields = approvedBoundaryFields(target, binding)
 return `{"catalog_path":${serializeEngineCatalogTarget(target)},"item_fingerprint":${JSON.stringify(fields.item_fingerprint)},"expected_boundary_hash":${JSON.stringify(fields.expected_boundary_hash)}}`
}

test('Parquet datasets expose separate metadata and exact read boundaries for the same item', async () => {
  const target = { engine_id: 3, version: 'catalog.path/v1', segments: [
    { term: 'service', kind: 'service', name: '' },
    { term: 'bucket', kind: 'bucket', name: 'reports' },
    { term: 'prefix', kind: 'prefix', name: 'dataset' }
  ] }
  const getFacts = async (_id, fingerprint) => ({
    schema_version: 'meta.data_item_authorization_facts/v1', engine_id: '3', item_type: 'object',
    full_name: 'reports/dataset', basis_state: 'complete', item_fingerprint: fingerprint, boundary_hash: 'b'.repeat(64),
    boundary: { layout: 'whole', metadata_target: {
      target, layout: 'whole', data_type: 'table', format: 'parquet', composition_digest: 'c'.repeat(64)
    } },
    whole_table_read: { item_fingerprint: fingerprint, boundary_hash: 'd'.repeat(64), scope: { format: 'parquet', rule_version: 1, root: target } }
  })
  const observed = await readNativeApprovalFacts(target, getFacts)
  assert.equal(observed.binding.boundary_hash, 'b'.repeat(64))
  assert.equal(approvedBoundaryFields(target, observed.readBinding).expected_boundary_hash, 'd'.repeat(64))
  await assert.rejects(() => readNativeApprovalFacts(target, async (id, fp) => {
    const facts = await getFacts(id, fp)
    facts.whole_table_read.scope.root = { ...target, segments: target.segments.slice(0, -1) }
    return facts
  }), /invalidDataItemBoundary/)
})

test('native approval observation accepts exact numeric IDs and requires the trusted complete typed boundary', async () => {
  const native = { engine_id: 2, version: 'catalog.path/v1', segments: [
    { term: 'server', kind: 'server', name: '' }, { term: 'schema', kind: 'namespace', name: 'a.b' },
    { term: 'table', kind: 'table', name: 'c' }
  ] }
  const read = async (id, fingerprint) => {
    assert.equal(id, '2')
    assert.match(fingerprint, /^[0-9a-f]{64}$/)
    return { schema_version: 'meta.data_item_authorization_facts/v1', item_fingerprint: fingerprint, basis_state: 'complete',
      boundary_hash: 'b'.repeat(64), boundary: { native_target: native } }
  }
  const observed = await observeNativeApprovalBinding(native, read)
  assert.equal(Object.isFrozen(observed), true)
  assert.equal(observed.boundary_hash, 'b'.repeat(64))
  await assert.rejects(observeNativeApprovalBinding(native, async (...args) => ({ ...await read(...args), basis_state: 'incomplete' })))
  const collision = { ...native, segments: [native.segments[0], { ...native.segments[1], name: 'a' }, { ...native.segments[2], name: 'b.c' }] }
  await assert.rejects(observeNativeApprovalBinding(native, async (...args) => ({ ...await read(...args), boundary: { native_target: collision } })))
  await assert.rejects(observeNativeApprovalBinding({ ...native, engine_id: 9007199254740992 }, () => { throw new Error('rounded identity reached owner') }))
  assert.throws(() => boundaryPayload({ ...native, engine_id: '2' }, undefined))
  for (const state of ['incomplete', 'needs_refresh', 'unsupported']) {
    const readState = async (...args) => ({ ...await read(...args), basis_state: state, boundary: null, boundary_hash: null })
    assert.deepEqual(await readNativeApprovalFacts(native, readState), { state, binding: null })
    await assert.rejects(observeNativeApprovalBinding(native, readState))
  }
  for (const basis_state of ['', 'unknown']) await assert.rejects(readNativeApprovalFacts(native, async (...args) => ({ ...await read(...args), basis_state })))
  await assert.rejects(readNativeApprovalFacts(native, async () => { throw new Error('dependency unavailable') }), /dependency unavailable/)
})

test('Git file approval accepts service, namespace, repository and ref paths', async () => {
  const native = { engine_id: 49, version: 'catalog.path/v1', segments: [
    { term: 'service', kind: 'service', name: '' },
    { term: 'namespace', kind: 'namespace', name: 'pampa0629' },
    { term: 'repository', kind: 'repository', name: 'gischain' },
    { term: 'ref', kind: 'branch', name: 'feature/api' },
    { term: 'directory', kind: 'directory', name: 'docs' },
    { term: 'file', kind: 'file', name: 'README.md' }
  ] }
  const name = 'pampa0629/gischain/branch:feature%2Fapi/docs/README.md'
  const candidate = Buffer.from(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(`49:${name}`))).toString('hex')
  const facts = { schema_version: 'meta.data_item_authorization_facts/v1', engine_id: '49', item_type: 'file', full_name: name,
    item_fingerprint: candidate, basis_state: 'complete', boundary_hash: 'c'.repeat(64), boundary: { layout: 'single', native_target: native } }
  const observed = await observeNativeApprovalBinding(native, async (id, fp) => { assert.equal(id, '49'); assert.equal(fp, candidate); return facts })
  assert.deepEqual(observed.native_target, native)
  const tag = structuredClone(native)
  tag.segments[3].kind = 'tag'
  await assert.rejects(observeNativeApprovalBinding(tag, async () => facts), /invalidDataItemBoundary/)
  await assert.rejects(observeNativeApprovalBinding(native, async () => ({ ...facts, full_name: name.replace('branch:', '') })), /invalidDataItemBoundary/)
  await assert.rejects(observeNativeApprovalBinding({ ...native, segments: native.segments.map((part, index) => index === 1 ? { ...part, name: '../owner' } : part) }, async () => facts), /invalidDataItemBoundary/)
})

const filePath = (name = 'Model.3DS') => ({ engine_id: 33, version: 'catalog.path/v1', segments: [
  { term: 'root', kind: 'root', name: '' }, { term: 'directory', kind: 'directory', name: 'models' }, { term: 'file', kind: 'file', name }
] })
const fileFacts = candidate => ({ schema_version: 'meta.data_item_authorization_facts/v1', engine_id: 33, item_type: 'file',
  item_fingerprint: candidate, basis_state: 'complete', boundary_hash: 'c'.repeat(64), boundary: { layout: 'single', file_composition: { format: '3ds', refs: [
    { target: filePath(), role: 'model', required: true, primary: true },
    { target: filePath('TEST.PNG'), role: 'texture', required: true, primary: false }
  ] } } })
test('file approval uses the exact primary fingerprint and freezes the full composition without submitting refs', async () => {
  const target = filePath()
  const candidate = Buffer.from(await crypto.subtle.digest('SHA-256', new TextEncoder().encode('33:models/Model.3DS'))).toString('hex')
  let calls = 0
  const binding = await observeNativeApprovalBinding(target, async (id, fp) => { calls++; assert.equal(id, '33'); assert.equal(fp, candidate); return fileFacts(fp) })
  assert.equal(calls, 1)
  assert.equal(binding.native_target, undefined)
  assert.equal(binding.file_composition.refs.length, 2)
  assert.equal(Object.isFrozen(binding.file_composition.refs[1].target.segments), true)
  assert.equal(approvedBoundaryFields(target, binding).expected_boundary_hash, 'c'.repeat(64))
  const command = JSON.parse(boundaryPayload({ ...target, engine_id: '33' }, binding))
  assert.equal(command.item_fingerprint, candidate)
  assert.equal('file_composition' in command, false)
  const textureFirst = await observeNativeApprovalBinding(target, async (_, fp) => { const facts = fileFacts(fp); facts.boundary.file_composition.refs.reverse(); return facts })
  assert.deepEqual(approvedBoundaryFields(target, textureFirst), approvedBoundaryFields(target, binding))
})
test('file candidates reject unrelated refs, ambiguous or incomplete composition and native-only old bindings', async () => {
  const changes = [f => { f.boundary.native_target = filePath() }, f => { f.boundary.layout = 'multi' },
    f => { f.engine_id = 34 }, f => { f.boundary.file_composition.format = 'obj' },
    f => { f.boundary.file_composition.refs[0].primary = false }, f => { f.boundary.file_composition.refs[1].primary = true },
    f => { f.boundary.file_composition.refs[0].required = false }, f => { delete f.boundary.file_composition.refs[1].primary },
    f => { f.boundary.file_composition.refs[1].target.engine_id = 34 },
    f => { f.boundary.file_composition.refs[1].target.segments[1].name = 'outside' },
    f => { f.boundary.file_composition.refs[1].target.segments[2].name = '../TEST.PNG' },
    f => { f.boundary.file_composition.refs.push(f.boundary.file_composition.refs[0]) }]
  for (const change of changes) await assert.rejects(observeNativeApprovalBinding(filePath(), async (_, fp) => { const f = fileFacts(fp); change(f); return f }))
  await assert.rejects(observeNativeApprovalBinding(filePath('TEST.PNG'), async (_, fp) => fileFacts(fp)))
  assert.throws(() => approvedBoundaryFields(filePath(), { item_fingerprint: 'a'.repeat(64), boundary_hash: 'b'.repeat(64), native_target: filePath() }))
  for (const state of ['incomplete', 'needs_refresh', 'unsupported']) assert.deepEqual(await readNativeApprovalFacts(filePath(), async (_, fp) => ({ ...fileFacts(fp), basis_state: state, boundary: null, boundary_hash: null })), { state, binding: null })
})

test('DAE approval binds the full model and texture set and rejects an incomplete boundary', async () => {
  const target = filePath('scene.dae')
  const makeFacts = fp => { const facts = fileFacts(fp); facts.boundary.file_composition.format = 'dae'; facts.boundary.file_composition.refs[0].target = target; return facts }
  const binding = await observeNativeApprovalBinding(target, async (_, fp) => makeFacts(fp))
  assert.equal(binding.file_composition.format, 'dae')
  assert.equal(binding.file_composition.refs.length, 2)
  assert.equal(JSON.parse(boundaryPayload({ ...target, engine_id: '33' }, binding)).expected_boundary_hash, 'c'.repeat(64))
  await assert.rejects(observeNativeApprovalBinding(target, async (_, fp) => { const facts = makeFacts(fp); facts.boundary.file_composition.refs[1].target = filePath('../outside.PNG'); return facts }))
  await assert.rejects(observeNativeApprovalBinding(target, async (_, fp) => { const facts = makeFacts(fp); facts.boundary.file_composition.format = 'obj'; return facts }))
})

const objectPath = (name = 'Model.3DS', bucket = 'models') => ({ engine_id: 33, version: 'catalog.path/v1', segments: [
  {term:'service',kind:'service',name:''}, {term:'bucket',kind:'bucket',name:bucket},
  {term:'prefix',kind:'prefix',name:'scene'}, {term:'object',kind:'object',name}
] })
const objectFacts = (candidate, format='3ds') => ({...fileFacts(candidate),item_type:'object',boundary:{layout:'single',file_composition:{format,refs:[
  {target:objectPath('model.'+format),role:'model',required:true,primary:true},
  ...(format === 'obj' ? [{target:objectPath('model.mtl'),role:'material_library',required:true,primary:false}] : []),
  ...(format === 'ifc' ? [] : [{target:objectPath(' tex.png   '),role:'texture',required:true,primary:false}])
]}}})
test('object model binding preserves bucket, prefix and names and never accepts wider or mixed targets', async () => {
  for (const format of ['ifc','3ds','dae','obj']) {
    const target = objectPath('model.'+format)
    const candidate = Buffer.from(await crypto.subtle.digest('SHA-256',new TextEncoder().encode(`33:models/scene/model.${format}`))).toString('hex')
    const binding = await observeNativeApprovalBinding(target, async (_,fp) => {assert.equal(fp,candidate);return objectFacts(fp,format)})
    assert.equal(binding.file_composition.format,format)
    assert.equal(approvedBoundaryFields(target,binding).item_fingerprint,candidate)
  }
  const mutations = [
    f => {f.item_type='file'},
    f => {f.boundary.file_composition.refs[1].target=objectPath('tex.png','other')},
    f => {f.boundary.file_composition.refs[1].target=filePath('tex.png')},
    f => {f.boundary.file_composition.refs[1].target.segments[2].name='outside'},
    f => {f.boundary.file_composition.refs[1].target.segments.pop()},
    f => {f.boundary.file_composition.refs[1].target.segments[3].name='../tex.png'}
  ]
  for (const format of ['3ds','dae']) for (const change of mutations) await assert.rejects(observeNativeApprovalBinding(objectPath('model.'+format), async (_,fp) => {const f=objectFacts(fp,format);change(f);return f}))
  const bucket = objectPath();bucket.segments.splice(2)
  await assert.rejects(readNativeApprovalFacts(bucket,()=>{throw new Error('bucket must not reach facts')}))
})

test('STL approval binds one exact required primary for FTP, NFS and MinIO and rejects added constituents', async () => {
  for (const [source, target] of [
    ['ftp', filePath('model.stl')],
    ['nfs', { ...filePath('model.stl'), engine_id: 14 }],
    ['minio', { ...objectPath('model.stl'), engine_id: 12 }]
  ]) {
    const candidate = Buffer.from(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(
      `${target.engine_id}:${target.segments.slice(1).map(part => part.name).join('/')}`))).toString('hex')
    const facts = () => ({ schema_version: 'meta.data_item_authorization_facts/v1', engine_id: target.engine_id,
      item_type: target.segments.at(-1).term, item_fingerprint: candidate, basis_state: 'complete',
      boundary_hash: 'd'.repeat(64), boundary: { layout: 'single', file_composition: { format: 'stl', refs: [
        { target: structuredClone(target), role: 'model', required: true, primary: true }
      ] } } })
    const binding = await observeNativeApprovalBinding(target, async (id, fp) => {
      assert.equal(id, String(target.engine_id), source); assert.equal(fp, candidate, source); return facts()
    })
    assert.equal(Object.isFrozen(binding.file_composition.refs[0].target.segments), true)
    const command = JSON.parse(boundaryPayload({ ...target, engine_id: String(target.engine_id) }, binding))
    assert.equal(command.item_fingerprint, candidate)
    assert.equal(command.expected_boundary_hash, 'd'.repeat(64))
    assert.equal('file_composition' in command, false)
    const mutations = [
      f => { const extra = structuredClone(f.boundary.file_composition.refs[0]); extra.primary = false; extra.role = 'texture'; extra.target.segments.at(-1).name = 'image.png'; f.boundary.file_composition.refs.push(extra) },
      f => { f.boundary.file_composition.refs[0].required = false },
      f => { f.boundary.file_composition.refs[0].primary = false },
      f => { f.boundary.file_composition.refs[0].target.engine_id = 99 },
      f => { f.boundary.file_composition.refs[0].target.segments.at(-1).name = 'other.stl' },
      f => { f.boundary.file_composition.format = 'fbx' }
    ]
    for (const mutate of mutations) await assert.rejects(observeNativeApprovalBinding(target, async () => {
      const changed = facts(); mutate(changed); return changed
    }), /invalidDataItemBoundary/, source)
    await assert.rejects(observeNativeApprovalBinding(target, async () => ({ ...facts(), basis_state: 'incomplete',
      boundary: null, boundary_hash: null })), /invalidDataItemBoundary/, source)
  }
})

test('GLB approval binds one exact required primary for FTP, NFS and MinIO and rejects added constituents', async () => {
  for (const [source, target] of [
    ['ftp', filePath('model.glb')],
    ['nfs', { ...filePath('model.glb'), engine_id: 14 }],
    ['minio', { ...objectPath('model.glb'), engine_id: 12 }]
  ]) {
    const candidate = Buffer.from(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(
      `${target.engine_id}:${target.segments.slice(1).map(part => part.name).join('/')}`))).toString('hex')
    const facts = () => ({ schema_version: 'meta.data_item_authorization_facts/v1', engine_id: target.engine_id,
      item_type: target.segments.at(-1).term, item_fingerprint: candidate, basis_state: 'complete',
      boundary_hash: 'd'.repeat(64), boundary: { layout: 'single', file_composition: { format: 'glb', refs: [
        { target: structuredClone(target), role: 'model', required: true, primary: true }
      ] } } })
    const binding = await observeNativeApprovalBinding(target, async (id, fp) => {
      assert.equal(id, String(target.engine_id), source); assert.equal(fp, candidate, source); return facts()
    })
    assert.equal(Object.isFrozen(binding.file_composition.refs[0].target.segments), true)
    const command = JSON.parse(boundaryPayload({ ...target, engine_id: String(target.engine_id) }, binding))
    assert.equal(command.item_fingerprint, candidate)
    assert.equal(command.expected_boundary_hash, 'd'.repeat(64))
    assert.equal('file_composition' in command, false)
    const mutations = [
      f => { const extra = structuredClone(f.boundary.file_composition.refs[0]); extra.primary = false; extra.role = 'texture'; extra.target.segments.at(-1).name = 'image.png'; f.boundary.file_composition.refs.push(extra) },
      f => { f.boundary.file_composition.refs[0].required = false },
      f => { f.boundary.file_composition.refs[0].primary = false },
      f => { f.boundary.file_composition.refs[0].target.engine_id = 99 },
      f => { f.boundary.file_composition.refs[0].target.segments.at(-1).name = 'other.glb' },
      f => { f.boundary.file_composition.format = 'fbx' }
    ]
    for (const mutate of mutations) await assert.rejects(observeNativeApprovalBinding(target, async () => {
      const changed = facts(); mutate(changed); return changed
    }), /invalidDataItemBoundary/, source)
    await assert.rejects(observeNativeApprovalBinding(target, async () => ({ ...facts(), basis_state: 'incomplete',
      boundary: null, boundary_hash: null })), /invalidDataItemBoundary/, source)
  }
})


test('FBX approval binds one exact required primary for FTP, NFS and MinIO and rejects added constituents', async () => {
  for (const [source, target] of [
    ['ftp', filePath('model.fbx')],
    ['nfs', { ...filePath('model.fbx'), engine_id: 14 }],
    ['minio', { ...objectPath('model.fbx'), engine_id: 12 }]
  ]) {
    const candidate = Buffer.from(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(
      `${target.engine_id}:${target.segments.slice(1).map(part => part.name).join('/')}`))).toString('hex')
    const facts = () => ({ schema_version: 'meta.data_item_authorization_facts/v1', engine_id: target.engine_id,
      item_type: target.segments.at(-1).term, item_fingerprint: candidate, basis_state: 'complete',
      boundary_hash: 'd'.repeat(64), boundary: { layout: 'single', file_composition: { format: 'fbx', refs: [
        { target: structuredClone(target), role: 'model', required: true, primary: true }
      ] } } })
    const binding = await observeNativeApprovalBinding(target, async (id, fp) => {
      assert.equal(id, String(target.engine_id), source); assert.equal(fp, candidate, source); return facts()
    })
    assert.equal(Object.isFrozen(binding.file_composition.refs[0].target.segments), true)
    const command = JSON.parse(boundaryPayload({ ...target, engine_id: String(target.engine_id) }, binding))
    assert.equal(command.item_fingerprint, candidate)
    assert.equal(command.expected_boundary_hash, 'd'.repeat(64))
    assert.equal('file_composition' in command, false)
    const mutations = [
      f => { const extra = structuredClone(f.boundary.file_composition.refs[0]); extra.primary = false; extra.role = 'texture'; extra.target.segments.at(-1).name = 'image.png'; f.boundary.file_composition.refs.push(extra) },
      f => { f.boundary.file_composition.refs[0].required = false },
      f => { f.boundary.file_composition.refs[0].primary = false },
      f => { f.boundary.file_composition.refs[0].target.engine_id = 99 },
      f => { f.boundary.file_composition.refs[0].target.segments.at(-1).name = 'other.fbx' },
      f => { f.boundary.file_composition.format = 'skp' }
    ]
    for (const mutate of mutations) await assert.rejects(observeNativeApprovalBinding(target, async () => {
      const changed = facts(); mutate(changed); return changed
    }), /invalidDataItemBoundary/, source)
    await assert.rejects(observeNativeApprovalBinding(target, async () => ({ ...facts(), basis_state: 'incomplete',
      boundary: null, boundary_hash: null })), /invalidDataItemBoundary/, source)
  }
})


test('glTF multi approval retains manifest, buffer and image; rejects false layouts and partial roles', async () => {
  for (const target of [filePath(' 原名 %.gltf'), objectPath(' 原名 %.gltf')]) {
    const fullName = target.segments.slice(1).map(part => part.name).join('/')
    const fingerprint = Buffer.from(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(`${target.engine_id}:${fullName}`))).toString('hex')
    const facts = () => {
      const image=structuredClone(target);image.segments.at(-1).name='literal%20.png'
      return {schema_version:'meta.data_item_authorization_facts/v1',engine_id:target.engine_id,item_type:target.segments.at(-1).term,item_fingerprint:fingerprint,basis_state:'complete',boundary_hash:'d'.repeat(64),boundary:{layout:'multi',file_composition:{format:'gltf',refs:[
        {target:structuredClone(target),role:'manifest',primary:true,required:true},
        {target:image,role:'image',primary:false,required:true}
      ]}}}
    }
    const binding=await observeNativeApprovalBinding(target,async()=>facts())
    assert.equal(binding.file_composition.refs[0].role,'manifest')
    assert.equal(binding.file_composition.refs[1].target.segments.at(-1).name,'literal%20.png')
    for(const mutate of [f=>{f.boundary.layout='single'},f=>{f.boundary.layout='whole'},f=>{f.boundary.file_composition.refs[0].role='model'},f=>{f.boundary.file_composition.refs[1].role='texture'},f=>{f.boundary.file_composition.refs[1].required=false}]) {
      await assert.rejects(observeNativeApprovalBinding(target,async()=>{const f=facts();mutate(f);return f}),/invalidDataItemBoundary/)
    }
    const embedded=facts();embedded.boundary.file_composition.refs.length=1
    assert.equal((await observeNativeApprovalBinding(target,async()=>embedded)).file_composition.refs.length,1)
  }
})

test('whole FileGDB keeps its root binding without freezing child membership', async () => {
 const root = { engine_id: 14, version: 'catalog.path/v1', segments: [{term:'root',kind:'root',name:''},{term:'directory',kind:'directory',name:'exports'},{term:'directory',kind:'directory',name:'public_test.gdb'}] }
 const scope = { format:'filegdb',rule_version:1,root }
 const read = async (_,fp) => ({schema_version:'meta.data_item_authorization_facts/v1',item_fingerprint:fp,engine_id:14,item_type:'file',full_name:'exports/public_test.gdb',basis_state:'complete',boundary_hash:'c'.repeat(64),boundary:{layout:'whole',scope}})
 const observed=await readNativeApprovalFacts(root,read)
 assert.deepEqual(observed.binding.scope,scope)
 assert.equal(observed.binding.native_target,undefined)
 assert.equal(observed.binding.file_composition,undefined)
 assert.deepEqual(approvedBoundaryFields(root,observed.binding),{item_fingerprint:observed.binding.item_fingerprint,expected_boundary_hash:'c'.repeat(64)})
 for(const bad of [{...scope,rule_version:2},{...scope,children:['a']},{...scope,root:{...root,engine_id:15}}]) {
   await assert.rejects(readNativeApprovalFacts(root,async(...args)=>({...await read(...args),boundary:{layout:'whole',scope:bad}})))
 }
 await assert.rejects(readNativeApprovalFacts(root,async(...args)=>({...await read(...args),boundary:{layout:'whole',scope,native_target:root}})))
})

test('native dataset approval binds the whole DataItem at its exact table root', async () => {
  const root = { engine_id: 21, version: 'catalog.path/v1', segments: [
    { term: 'server', kind: 'server', name: '' },
    { term: 'schema', kind: 'namespace', name: 'sdx' },
    { term: 'table', kind: 'table', name: 'railway_network_demo' }
  ] }
  const facts = (_, fingerprint) => ({
    schema_version: 'meta.data_item_authorization_facts/v1', engine_id: 21, item_type: 'table',
    full_name: 'sdx.railway_network_demo', item_fingerprint: fingerprint, basis_state: 'complete',
    boundary_hash: 'c'.repeat(64), boundary: {
      layout: 'whole', scope: { format: 'native_dataset', rule_version: 1, root: structuredClone(root) }
    }
  })
  const binding = await observeNativeApprovalBinding(root, facts)
  assert.deepEqual(binding.scope, facts().boundary.scope)
  assert.equal(binding.native_target, undefined)
  assert.deepEqual(approvedBoundaryFields(root, binding), {
    item_fingerprint: binding.item_fingerprint, expected_boundary_hash: 'c'.repeat(64)
  })
  for (const change of [
    f => { f.boundary.layout = 'single' },
    f => { f.boundary.native_target = root },
    f => { f.boundary.scope.rule_version = 2 },
    f => { f.boundary.scope.root.engine_id = 22 },
    f => { f.boundary.scope.root.segments[2].name += '_node' },
    f => { f.boundary.scope.children = ['railway_network_demo_node'] },
    f => { f.full_name += '_node' },
    f => { f.item_type = 'file' }
  ]) {
    await assert.rejects(observeNativeApprovalBinding(root, (...args) => {
      const changed = facts(...args)
      change(changed)
      return changed
    }), /invalidDataItemBoundary/)
  }
  for (const change of [
    path => { path.segments[1].term = 'database' },
    path => { path.segments[2].kind = 'view' }
  ]) {
    const invalid = structuredClone(root)
    change(invalid)
    assert.throws(() => approvedBoundaryFields(invalid, {
      ...binding, scope: { ...binding.scope, root: invalid }
    }), /invalidDataItemBoundary/)
  }
})

test('ENVI approval requires a complete same-directory raster/header pair', async () => {
 for (const target of [filePath(' 原名 %.img'),objectPath(' 原名 %.dat')]) {
  const fullName=target.segments.slice(1).map(v=>v.name).join('/')
  const fingerprint=Buffer.from(await crypto.subtle.digest('SHA-256',new TextEncoder().encode(`${target.engine_id}:${fullName}`))).toString('hex')
  const facts=()=>{const header=structuredClone(target);header.segments.at(-1).name=' 原名 %.HDR';return {schema_version:'meta.data_item_authorization_facts/v1',engine_id:target.engine_id,item_type:target.segments.at(-1).term,item_fingerprint:fingerprint,basis_state:'complete',boundary_hash:'a'.repeat(64),boundary:{layout:'multi',file_composition:{format:'envi',refs:[{target:structuredClone(target),role:'raster',primary:true,required:true},{target:header,role:'header',primary:false,required:true}]}}}}
  const binding=await observeNativeApprovalBinding(target,async()=>facts())
  assert.equal(binding.file_composition.refs.length,2)
  for(const change of [f=>{f.boundary.layout='single'},f=>{f.boundary.file_composition.refs.pop()},f=>{f.boundary.file_composition.refs[1].required=false},f=>{f.boundary.file_composition.refs[0].role='model'},f=>{f.boundary.file_composition.refs[1].target.segments.at(-1).name='secret.png'}]) {
   await assert.rejects(observeNativeApprovalBinding(target,async()=>{const f=facts();change(f);return f}),/invalidDataItemBoundary/)
  }
 }
})

test('KML, KMZ, NetCDF, GIM and HTML approval requires one exact file with the expected role', async () => {
  for (const extension of ['kml', 'kmz', 'nc', 'nc4', 'cdf', 'html', 'gim']) {
    const format = ['nc', 'nc4', 'cdf'].includes(extension) ? 'netcdf' : extension
    const role = { html: 'main', gim: 'model' }[format] || 'container'
    const target = filePath(`field-sites.${extension.toUpperCase()}`)
    const facts = (path, fingerprint) => ({
      schema_version: 'meta.data_item_authorization_facts/v1',
      engine_id: path.engine_id,
      item_type: path.segments.at(-1).term,
      full_name: path.segments.slice(1).map(part => part.name).join('/'),
      item_fingerprint: fingerprint,
      basis_state: 'complete',
      boundary_hash: 'd'.repeat(64),
      boundary: {
        layout: 'single',
        file_composition: {
          format,
          refs: [{ target: structuredClone(path), role, primary: true, required: true }]
        }
      }
    })
    const binding = await observeNativeApprovalBinding(target, async (_, fingerprint) => facts(target, fingerprint))
    assert.deepEqual(binding.file_composition.refs[0].target, target)
    for (const change of [
      ...['main', 'container', 'model'].filter(other => other !== role).map(other => value => {
        value.boundary.file_composition.refs[0].role = other
      }),
      value => { value.boundary.layout = 'multi' },
      value => { value.boundary.file_composition.refs[0].target = filePath(`another.${extension}`) },
      value => { value.boundary.file_composition.refs[0].required = false },
      value => { value.boundary.file_composition.refs.push({ target: filePath('extra.png'), role: 'texture', primary: false, required: true }) }
    ]) {
      await assert.rejects(observeNativeApprovalBinding(target, async (_, fingerprint) => {
        const value = facts(target, fingerprint)
        change(value)
        return value
      }), /invalidDataItemBoundary/)
    }
    const object = objectPath(`field-sites.${extension}`)
    if (format === 'gim') {
      const approved = await observeNativeApprovalBinding(object, async (_, fingerprint) => facts(object, fingerprint))
      assert.deepEqual(approved.file_composition.refs[0].target, object)
    }
    for (const invalid of [filePath('field-sites.htm'), filePath('field-sites.gml'), filePath('field-sites.netcdf'), format === 'gim' ? objectPath('field-sites.gim.txt') : object]) {
      await assert.rejects(observeNativeApprovalBinding(invalid, async (_, fingerprint) => (
        facts(invalid, fingerprint)
      )), /invalidDataItemBoundary/)
    }
  }
})

test('TIFF approval preserves the scanned layout and exact image boundary', async () => {
  const target = filePath('scene.TIF')
  const makeFacts = (fingerprint, layout) => ({
    schema_version: 'meta.data_item_authorization_facts/v1',
    engine_id: target.engine_id,
    item_type: 'file',
    item_fingerprint: fingerprint,
    basis_state: 'complete',
    boundary_hash: 'a'.repeat(64),
    boundary: {
      layout,
      file_composition: { format: 'tiff', source_layout: layout, refs: [
        { target: structuredClone(target), role: 'image', primary: true, required: true },
        ...(layout === 'multi' ? [{ target: filePath('scene.TIF.msk'), role: 'mask', primary: false, required: false }] : [])
      ] }
    }
  })
  for (const layout of ['single', 'multi']) {
    const binding = await observeNativeApprovalBinding(target, async (_, fingerprint) => makeFacts(fingerprint, layout))
    assert.equal(binding.file_composition.source_layout, layout)
  }
  for (const invalidate of [
    facts => { facts.boundary.layout = 'multi' },
    facts => { delete facts.boundary.file_composition.source_layout },
    facts => { facts.boundary.file_composition.refs[0].role = 'model' },
    facts => { facts.boundary.file_composition.refs.push({ target: filePath('scene.TIF.msk'), role: 'mask', primary: false, required: false }) },
    facts => { facts.boundary.file_composition.refs.push({ target: filePath('extra.tif'), role: 'image', primary: false, required: true }) },
    facts => { facts.boundary.file_composition.refs[0].target.segments.at(-1).name = 'other.tif' }
  ]) {
    await assert.rejects(observeNativeApprovalBinding(target, async (_, fingerprint) => {
      const facts = makeFacts(fingerprint, 'single')
      invalidate(facts)
      return facts
    }), /invalidDataItemBoundary/)
  }
})

test('TIFF approval keeps optional companions inside the exact file or object parent', async () => {
  for (const makePath of [filePath, objectPath]) {
    const primary = makePath('sample.tiff')
    const make = fp => ({
      ...fileFacts(fp), item_type: primary.segments.at(-1).term,
      boundary: { layout: 'multi', file_composition: { format: 'tiff', source_layout: 'multi', refs: [
        { target: primary, role: 'image', primary: true, required: true },
        { target: makePath('sample.tiff.aux.xml'), role: 'auxiliary_metadata', primary: false, required: false }
      ] } }
    })
    const binding = await observeNativeApprovalBinding(primary, async (_, fp) => make(fp))
    assert.deepEqual(binding.file_composition, make('').boundary.file_composition)
    for (const change of [
      refs => refs.pop(),
      refs => { refs[1].role = 'image' },
      refs => { refs[1].target.engine_id = 99 },
      refs => { refs[1].target.segments.at(-2).name = 'other' },
      refs => refs[1].target.segments.splice(-1, 0, structuredClone(refs[1].target.segments.at(-2)))
    ]) {
      await assert.rejects(observeNativeApprovalBinding(primary, async (_, fp) => {
        const facts = make(fp)
        change(facts.boundary.file_composition.refs)
        return facts
      }), /invalidDataItemBoundary/)
    }
  }
})

test('GeoPackage and GRIB bindings require one exact container and a matching extension', async () => {
  for (const [format, ext, path] of [
    ['geopackage', 'GPKG', filePath], ['grib', 'grb', filePath], ['grib', 'GRIB2', objectPath], ['grib', 'grb1', objectPath]
  ]) {
    const primary = path('field.' + ext)
    const read = (target, role = 'container', extra = []) => observeNativeApprovalBinding(target, async (_, fp) => ({
      ...fileFacts(fp), item_type: target.segments.at(-1).term,
      boundary: { layout: 'single', file_composition: { format, refs: [{ target, role, required: true, primary: true }, ...extra] } }
    }))
    assert.equal((await read(primary)).file_composition.format, format)
    await assert.rejects(read(primary, 'model'))
    await assert.rejects(read(primary, 'container', [{ target: path('other.dat'), role: 'data', primary: false, required: true }]))
    await assert.rejects(read(path('field.txt')))
    if (format === 'geopackage') await assert.rejects(read(objectPath('field.gpkg')))
  }
})

test('metadata-only file and native identities preserve exact targets and reject ambiguous facts', async () => {
 for (const target of [filePath('nodes.gpkg'), {engine_id:33,version:'catalog.path/v1',segments:[{term:'service',kind:'service',name:''},{term:'index',kind:'index',name:'a.b / 中文'}]}, {engine_id:'9007199254740993',version:'catalog.path/v1',segments:[{term:'service',kind:'service',name:''},{term:'index',kind:'index',name:'exact id'}]}, {engine_id:33,version:'catalog.path/v1',segments:[{term:'root',kind:'root',name:''},{term:'directory',kind:'directory',name:'scene'}]}, {engine_id:33,version:'catalog.path/v1',segments:[{term:'service',kind:'service',name:''},{term:'bucket',kind:'bucket',name:'bucket'},{term:'prefix',kind:'prefix',name:'scene'}]}]) {
  const scope=['directory','bucket','prefix'].includes(target.segments.at(-1).term),layout=scope?'whole':'single'
  const itemType=scope?target.segments.at(-1).term==='directory'?'file':'object':target.segments.at(-1).term
  const fullName=target.segments.slice(1).map(part=>part.name).join(['file','object','directory','bucket','prefix'].includes(target.segments.at(-1).kind)?'/':'.')
  const make = fingerprint => ({schema_version:'meta.data_item_authorization_facts/v1',engine_id:target.engine_id,item_type:itemType,full_name:fullName,item_fingerprint:fingerprint,basis_state:'complete',boundary_hash:'d'.repeat(64),boundary:{layout,metadata_target:{target,layout,data_type:'container',format:'geopackage',composition_digest:'a'.repeat(64)}}})
  const observed=await readNativeApprovalFacts(target,async(_,fp)=>make(fp))
  assert.equal(observed.state,'complete')
  assert.equal(Object.isFrozen(observed.binding.metadata_target.target.segments),true)
  assert.deepEqual(approvedBoundaryFields(target,observed.binding),{item_fingerprint:observed.binding.item_fingerprint,expected_boundary_hash:'d'.repeat(64)})
  for (const change of [facts=>({...facts,boundary:{...facts.boundary,native_target:target}}),facts=>({...facts,full_name:fullName+'wrong'}),facts=>({...facts,boundary:{...facts.boundary,metadata_target:{...facts.boundary.metadata_target,format:null}}})]) {
   await assert.rejects(readNativeApprovalFacts(target,async(_,fp)=>change(make(fp))))
  }
 }
})


test('native object approval binds one exact object and rejects wider or ambiguous owner facts', async () => {
 const target=objectPath('订单.csv')
 const facts=fp=>({schema_version:'meta.data_item_authorization_facts/v1',engine_id:33,item_type:'object',full_name:'models/scene/订单.csv',item_fingerprint:fp,boundary_hash:'b'.repeat(64),basis_state:'complete',boundary:{layout:'single',native_target:structuredClone(target)}})
 const binding=await observeNativeApprovalBinding(target,async(_,fp)=>facts(fp))
 assert.deepEqual(binding.native_target,target)
 assert.equal(binding.metadata_target,undefined)
 for(const mutate of [f=>{f.boundary.layout='multi'},f=>{f.full_name='other.csv'},f=>{f.boundary.file_composition={}},f=>{f.boundary.scope={}},f=>{f.boundary.native_target.segments[1].name='other'},f=>{f.boundary.native_target.segments[2].name='..'},f=>{f.item_type='file'},f=>{f.engine_id=34}]) {
 await assert.rejects(observeNativeApprovalBinding(target,async(_,fp)=>{const f=facts(fp);mutate(f);return f}))
 }
 assert.throws(()=>approvedBoundaryFields(objectPath('客户.csv'),binding))
})
test('SuperMap approval binds the SMWU and the same-basename UDB/UDD pair as distinct data items', async () => {
  const workspace = filePath('China400_E-map.SMWU')
  const database = filePath('China400_E-map.UDB')
  const attributes = filePath('China400_E-map.udd')
  const ref = (target, role, primary) => ({ target, role, primary, required: true })
  const facts = (fingerprint, format, layout, refs) => ({
    ...fileFacts(fingerprint),
    boundary: { layout, file_composition: { format, refs: structuredClone(refs) } },
  })
  const readWorkspace = (_, fingerprint) => facts(fingerprint, 'smwu', 'single', [ref(workspace, 'main', true)])
  const readDatabase = (_, fingerprint) => facts(fingerprint, 'udb', 'multi', [
    ref(database, 'main', true),
    ref(attributes, 'attributes', false),
  ])
  assert.deepEqual((await observeNativeApprovalBinding(workspace, readWorkspace)).file_composition.refs, [ref(workspace, 'main', true)])
  assert.deepEqual((await observeNativeApprovalBinding(database, readDatabase)).file_composition.refs, [
    ref(database, 'main', true),
    ref(attributes, 'attributes', false),
  ])

  await assert.rejects(observeNativeApprovalBinding(workspace, (_, fingerprint) => facts(fingerprint, 'smwu', 'single', [
    ref(workspace, 'main', true), ref(database, 'attributes', false),
  ])))
  for (const alter of [
    observed => { observed.boundary.layout = 'single' },
    observed => { observed.boundary.file_composition.refs.pop() },
    observed => { observed.boundary.file_composition.refs[1].required = false },
    observed => { observed.boundary.file_composition.refs[1].role = 'main' },
    observed => { observed.boundary.file_composition.refs[1].target = filePath('Other.udd') },
    observed => { observed.boundary.file_composition.refs[1].target = filePath('China400_E-map.dbf') },
  ]) {
    await assert.rejects(observeNativeApprovalBinding(database, (_, fingerprint) => {
      const observed = readDatabase(null, fingerprint)
      alter(observed)
      return observed
    }))
  }
})

test('existing GeoJSON and JPEG owner compositions support exact object approval',async()=>{
 for(const [format,extension,role] of [['geojson','geojson','data'],['jpeg','jpg','image'],['jpeg','jpeg','image']]) {
 const target=objectPath('sample.'+extension)
 const binding=await observeNativeApprovalBinding(target,async(_,fp)=>({...objectFacts(fp),boundary:{layout:'single',file_composition:{format,refs:[{target,role,required:true,primary:true}]}}}))
 assert.equal(binding.file_composition.format,format)
 assert.throws(()=>approvedBoundaryFields(objectPath('other.'+extension),binding))
 }
})

test('HDFS preserves metadata identity and accepts only a matching single file for read', async () => {
  for (const format of ['csv', 'json', 'parquet']) {
    const target = filePath('orders.' + format)
    const read = async (_id, fp) => ({
      schema_version: 'meta.data_item_authorization_facts/v1', engine_id: 33, item_type: 'file',
      full_name: 'models/orders.' + format, basis_state: 'complete', item_fingerprint: fp, boundary_hash: 'a'.repeat(64),
      boundary: { layout: 'single', metadata_target: {
        target, layout: 'single', data_type: 'table', format, composition_digest: 'c'.repeat(64)
      } },
      single_file_read: { item_fingerprint: fp, boundary_hash: 'b'.repeat(64), file_composition: {
        format, refs: [{ target, role: 'main', required: true, primary: true }]
      } }
    })
    const observed = await readNativeApprovalFacts(target, read)
    assert.equal(approvedBoundaryFields(target, observed.binding).expected_boundary_hash, 'a'.repeat(64))
    assert.equal(approvedBoundaryFields(target, observed.readBinding).expected_boundary_hash, 'b'.repeat(64))
    await assert.rejects(() => readNativeApprovalFacts(target, async (...args) => {
      const facts = await read(...args)
      facts.single_file_read.file_composition.refs[0].target = filePath('other.' + format)
      return facts
    }), /invalidDataItemBoundary/)
  }
})
