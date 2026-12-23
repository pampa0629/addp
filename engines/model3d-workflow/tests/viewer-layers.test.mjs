// Run with node --test tests/viewer-layers.test.mjs after installing the pinned Three.js.
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {runInNewContext} from 'node:vm';
import * as T from 'three';
import {mergeGeometries} from 'three/addons/utils/BufferGeometryUtils.js';

const html = readFileSync(new URL('../viewer.html',import.meta.url),'utf8');
const code = html.split('<script id="layer-rendering">')[1].split('</script>')[0];
const prepare = runInNewContext(code + '\nprepareLayers',{Float32Array});

function setup(name, children, axes='east,up,south') {
  const root = new T.Group(), layer = new T.Group();
  root.add(layer);
  layer.position.set(1,2,3);
  layer.add(...children);
  root.updateMatrixWorld(true);
  const doc = {scenes:[{nodes:[0]}], nodes:[{name,children:children.map((_,i)=>i+1),extras:{axes,appearance:'illustrative'}}]};
  const update = prepare(T,mergeGeometries,root,doc);
  return {root,layer,update};
}

test('batches only matching opaque geometry in the layer coordinate system', () => {
  const paint = new T.MeshStandardMaterial();
  const meshes = Array.from({length:32}, (_,i) => {
    const m = new T.Mesh(new T.BoxGeometry(),paint);
    m.position.x = i;
    return m;
  });
  const extra = meshes[0].clone();
  extra.position.x = -4;
  const transparent = new T.Mesh(new T.BoxGeometry(),new T.MeshStandardMaterial({transparent:true}));
  const {layer} = setup('Buildings',[...meshes, extra,transparent]);
  assert.equal(layer.children.length,4);
  assert.equal(transparent.parent,layer);
  assert.equal(extra.parent,layer);
  assert.equal(meshes[0].parent,layer);
  const batch = layer.children.find(mesh => ![meshes[0],extra,transparent].includes(mesh));
  assert.equal(batch.geometry.index.count,31*36);
  assert.deepEqual(new T.Box3().setFromObject(batch).min.toArray(),[1.5,1.5,2.5]);
  assert.deepEqual(new T.Box3().setFromObject(batch).max.toArray(),[32.5,2.5,3.5]);
});

function vehicles() {
  const paint = new T.MeshStandardMaterial({map:new T.Texture()});
  paint.name='pearl';
  const car = new T.Group();
  car.userData={visual_style:'estate',visual_paint:'pearl'};
  car.add(new T.Mesh(new T.BoxGeometry(5,1.5,2),paint));
  return Array.from({length:32}, () => car.clone());
}

test('far vehicles share a batch, near meshes retain textures, layer toggles refresh culling', () => {
  const cars=vehicles();
  cars[0].position.z=296;
  cars[1].position.x=5000;
  const {layer,update}=setup('Vehicles',cars);
  const camera=new T.PerspectiveCamera(60,1,.1,4000);
  camera.position.set(1,2,303);
  update(camera,600);
  const proxy=layer.children.find(m=>m.isInstancedMesh);
  assert.equal(proxy.count,30);
  assert.ok(cars[0].visible && cars[0].children[0].material.map.isTexture);
  assert.ok(!cars[1].visible && !cars[2].visible);
  layer.visible=false;
  camera.position.z=53;
  update(camera,600);
  layer.visible=true;
  update(camera,600);
  assert.equal(proxy.count,0);
  assert.ok(!cars[0].visible && cars[2].visible);
  camera.position.z=1100;
  update(camera,600);
  assert.equal(proxy.count,31);
  assert.ok(!cars[0].visible);
});

test('an unrelated GLB named Vehicles is unchanged', () => {
  const cars=vehicles();
  const {layer}=setup('Vehicles',cars,'other');
  assert.deepEqual(layer.children,cars);
});

test('splits large batches and preserves material boundaries and singletons', () => {
  const materials = [new T.MeshStandardMaterial(),new T.MeshStandardMaterial()];
  const meshes = Array.from({length:131},(_,i) => new T.Mesh(new T.BoxGeometry(),materials[Number(i>=129)]));
  const {layer}=setup('TreeCandidates',meshes);
  assert.equal(layer.children.length,3);
  assert.equal(meshes[128].parent,layer);
  assert.deepEqual(layer.children.map(m=>m.geometry.index.count),[36,128*36,2*36]);
  assert.equal(layer.children[2].material,materials[1]);
});
