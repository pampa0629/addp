#!/usr/bin/env python3
"""
多输出端口功能测试

测试 split_by_area 算子和端口引用机制。
"""

import json
import unittest

from workflow_engine import GeoPythonWorkflowRunner, execute_workflow


def build_multiport_workflow():
    return {
        "tasks": [
            {
                "id": "project_data",
                "operator": "vector_reproject",
                "params": {
                    "input_gdf": {
                        "type": "FeatureCollection",
                        "features": [
                            {
                                "type": "Feature",
                                "geometry": {
                                    "type": "Point",
                                    "coordinates": [116.404, 39.915],
                                },
                                "properties": {"name": "Point1"},
                            },
                            {
                                "type": "Feature",
                                "geometry": {
                                    "type": "Point",
                                    "coordinates": [116.414, 39.925],
                                },
                                "properties": {"name": "Point2"},
                            },
                        ],
                    },
                    "target_crs": "EPSG:3857",
                },
                "depends_on": [],
            },
            {
                "id": "load_data",
                "operator": "buffer",
                "params": {
                    "input_gdf": {"$ref": "project_data"},
                    "distance": 0.01,
                },
                "depends_on": ["project_data"],
            },
            {
                "id": "split_task",
                "operator": "split_by_area",
                "params": {
                    "input_gdf": {"$ref": "load_data"},
                    "threshold": 0.0003,
                },
                "depends_on": ["load_data"],
            },
            {
                "id": "process_large",
                "operator": "get_area",
                "params": {
                    "input_gdf": {"$ref": "split_task", "port": "large"},
                },
                "depends_on": ["split_task"],
            },
            {
                "id": "process_small",
                "operator": "get_area",
                "params": {
                    "input_gdf": {"$ref": "split_task", "port": "small"},
                },
                "depends_on": ["split_task"],
            },
        ],
    }


class MultiPortWorkflowTest(unittest.TestCase):
    def test_execute_workflow_resolves_named_output_ports(self):
        result = execute_workflow(build_multiport_workflow())

        self.assertEqual(result["status"], "success", result.get("error"))
        final_result = json.loads(result["final_result"])
        self.assertIn("features", final_result)

    def test_engine_keeps_split_outputs_by_port_name(self):
        from pyproj import CRS

        result = GeoPythonWorkflowRunner().execute(build_multiport_workflow())
        assert result.task_order[:3] == ['project_data', 'load_data', 'split_task']
        projected = json.loads(result.all_results['project_data'])
        assert CRS.from_user_input(projected['crs']['properties']['name']).to_epsg() == 3857
        assert set(json.loads(result.all_results['split_task'])) == {'large','small'}
        assert 'process_large' in result.all_results and 'process_small' in result.all_results



if __name__ == "__main__":
    unittest.main()


def test_building_regularize_workflow_keeps_review_and_model_inputs_separate():
    def feature(ring, name):
        return {'type': 'Feature', 'properties': {'name': name},
                'geometry': {'type': 'Polygon', 'coordinates': [ring]}}

    source = {'type': 'FeatureCollection', 'features': [
        feature([[0, 0], [.001, 0], [.001, .001], [0, .001], [0, 0]], 'square'),
        feature([[.002, 0], [.003, 0], [.002, .001], [.002, 0]], 'triangle')]}
    tasks = [
        {'id': 'utm', 'operator': 'vector_reproject', 'depends_on': [],
         'params': {'input_gdf': source, 'target_crs': 'EPSG:32631'}},
        {'id': 'fit', 'operator': 'building_regularize', 'depends_on': ['utm'],
         'params': {'input_gdf': {'$ref': 'utm'}}},
    ]
    for port in ['result', 'review']:
        tasks.append({'id': port, 'operator': 'get_area', 'depends_on': ['fit'],
                      'params': {'input_gdf': {'$ref': 'fit', 'port': port}}})
    outputs = GeoPythonWorkflowRunner().execute({'tasks': tasks}).all_results
    accepted = json.loads(outputs['result'])['features']
    review = json.loads(outputs['review'])['features']
    assert [row['properties']['name'] for row in accepted] == ['square']
    assert [row['properties']['review_reason'] for row in review] == ['triangle']
    assert review[0]['geometry'] == json.loads(outputs['utm'])['features'][1]['geometry']


def test_building_review_merge_explicitly_marks_review_rows_for_3d_preview():
    def feature(ring, name, **properties):
        return {'type': 'Feature', 'properties': {'name': name, **properties},
                'geometry': {'type': 'Polygon', 'coordinates': [ring]}}

    result = {'type': 'FeatureCollection', 'features': [
        feature([[0, 0], [2, 0], [2, 1], [0, 1], [0, 0]], 'accepted')]}
    review = {'type': 'FeatureCollection', 'features': [
        feature([[3, 0], [4, 0], [3.5, .7], [3, 0]], 'triangle', review_reason='triangle')]}
    tasks = [
        {'id': 'accepted', 'operator': 'vector_reproject', 'depends_on': [],
         'params': {'input_gdf': result, 'target_crs': 'EPSG:3857'}},
        {'id': 'uncertain', 'operator': 'vector_reproject', 'depends_on': [],
         'params': {'input_gdf': review, 'target_crs': 'EPSG:3857'}},
        {'id': 'merged', 'operator': 'building_review_merge', 'depends_on': ['accepted', 'uncertain'],
         'params': {'result': {'$ref': 'accepted'}, 'review': {'$ref': 'uncertain'}}},
    ]
    outputs = GeoPythonWorkflowRunner().execute({'tasks': tasks}).all_results
    merged = json.loads(outputs['merged'])['features']
    assert [row['properties']['name'] for row in merged] == ['accepted', 'triangle']
    assert [row['properties']['building_review'] for row in merged] == [False, True]
    assert merged[1]['properties']['review_reason'] == 'triangle'


def test_building_fusion_workflow_separates_stable_and_unconfirmed_boundaries():
    tasks = []
    for name, intervals in [('proposals', [(0, 1), (2, 3), (3, 4)]),
                            ('north', [(0, 1), (2, 4)]), ('south', [(3, 4), (0, 1), (2, 3)])]:
        features = []
        for x, y in intervals:
            ring = [[x, 0], [y, 0], [y, 1], [x, 1], [x, 0]]
            features.append({'type': 'Feature', 'properties': {'id': x},
                             'geometry': {'type': 'Polygon', 'coordinates': [ring]}})
        tasks.append({'id': name, 'operator': 'vector_reproject', 'depends_on': [],
                      'params': {'input_gdf': {'type': 'FeatureCollection', 'features': features},
                                 'target_crs': 'EPSG:3857'}})
    tasks.append({'id': 'fuse', 'operator': 'building_fusion', 'depends_on': ['proposals', 'north', 'south'],
                  'params': {'input_gdf': {'$ref': 'proposals'}, 'evidence_a': {'$ref': 'north'},
                             'evidence_b': {'$ref': 'south'}}})
    for port in ('result', 'review'):
        tasks.append({'id': port, 'operator': 'get_area', 'depends_on': ['fuse'],
                      'params': {'input_gdf': {'$ref': 'fuse', 'port': port}}})
    outputs = GeoPythonWorkflowRunner().execute({'tasks': tasks}).all_results
    assert [f['properties']['id'] for f in json.loads(outputs['result'])['features']] == [0]
    review = json.loads(outputs['review'])['features']
    assert [f['properties']['id'] for f in review] == [2, 3]
    assert all(f['properties']['review_reason'] == 'ambiguous' for f in review)

    tasks[3]['params']['report_coverage'] = True
    covered = GeoPythonWorkflowRunner().execute({'tasks': tasks}).all_results
    assert [f['properties']['cover_ab'] for f in json.loads(covered['result'])['features']] == [1.]
    review = json.loads(covered['review'])['features']
    assert [(f['properties']['review_reason'], f['properties']['cover_ab']) for f in review] == [
        ('ambiguous', 1.), ('ambiguous', 1.)]

    priority = {'id': 'priority', 'operator': 'filter_by_attribute', 'depends_on': ['fuse'],
                'params': {'input_gdf': {'$ref': 'fuse', 'port': 'review'},
                           'field': 'cover_ab', 'operator': '>', 'value': .5}}
    measure = {'id': 'measure', 'operator': 'get_area', 'depends_on': ['priority'],
               'params': {'input_gdf': {'$ref': 'priority'}}}
    selected = GeoPythonWorkflowRunner().execute({'tasks': tasks + [priority, measure]}).all_results
    assert json.loads(selected['measure'])['features'] == review

    tasks[3]['params']['evidence_b'] = {'$ref': 'north'}
    tasks[3]['depends_on'] = ['proposals', 'north']
    rejected = execute_workflow({'tasks': tasks})
    assert rejected['status'] == 'failed'


def test_building_supplement_workflow_consumes_fusion_and_preserves_review():
    tasks = []
    for name, positions in [('base', [0]), ('fit', [0, 2, 4]), ('a', [0, 4]), ('b', [0, 2, 4]), ('c', [2, 4])]:
        features = []
        for x in positions:
            ring = [[x, 0], [x+1, 0], [x+1, 1], [x, 1], [x, 0]]
            props = dict(id=x, building_decision='pass', building_reason='supported',
                         building_threshold=.5, building_score=.9)
            features.append({'type': 'Feature', 'properties': props,
                             'geometry': {'type': 'Polygon', 'coordinates': [ring]}})
        tasks.append({'id': name, 'operator': 'vector_reproject', 'depends_on': [],
                      'params': {'input_gdf': {'type': 'FeatureCollection', 'features': features},
                                 'target_crs': 'EPSG:3857'}})
    tasks.append({'id': 'fuse', 'operator': 'building_fusion', 'depends_on': ['fit', 'a', 'b', 'c'],
                  'params': {'input_gdf': {'$ref': 'fit'}, 'evidence_a': {'$ref': 'a'},
                             'evidence_b': {'$ref': 'b'}, 'evidence_c': {'$ref': 'c'}}})
    tasks.append({'id': 'fill', 'operator': 'building_supplement', 'depends_on': ['base', 'fuse'],
                  'params': {'input_gdf': {'$ref': 'base'}, 'candidate_a': {'$ref': 'fuse', 'port': 'result'}}})
    for port in ('result', 'review'):
        tasks.append({'id': port, 'operator': 'get_area', 'depends_on': ['fill'],
                      'params': {'input_gdf': {'$ref': 'fill', 'port': port}}})
    outputs = GeoPythonWorkflowRunner().execute({'tasks': tasks}).all_results
    assert [f['properties']['id'] for f in json.loads(outputs['result'])['features']] == [0, 2, 4]
    review = json.loads(outputs['review'])['features']
    assert len(review) == 1 and review[0]['properties']['review_reason'] == 'overlap'


def test_building_split_workflow_exposes_kept_and_reviewed_parents():
    tasks = []
    for name, intervals in [('base', [(0, 2), (3, 5)]), ('fit', [(0, 1), (1, 2)]),
                            ('a', [(0, 1), (1, 2), (3, 4), (4, 5)]), ('b', [(0, 1), (1, 2)])]:
        features = []
        for x, y in intervals:
            ring = [[x, 0], [y, 0], [y, 1], [x, 1], [x, 0]]
            props = dict(id=x, building_decision='pass', building_reason='supported',
                         building_threshold=.5, building_score=.9)
            features.append({'type': 'Feature', 'properties': props,
                             'geometry': {'type': 'Polygon', 'coordinates': [ring]}})
        tasks.append({'id': name, 'operator': 'vector_reproject', 'depends_on': [],
                      'params': {'input_gdf': {'type': 'FeatureCollection', 'features': features},
                                 'target_crs': 'EPSG:3857'}})
    tasks.append({'id': 'split', 'operator': 'building_split', 'depends_on': ['base', 'fit', 'a', 'b'],
                  'params': {'input_gdf': {'$ref': 'base'}, 'candidates': {'$ref': 'fit'},
                             'evidence_a': {'$ref': 'a'}, 'evidence_b': {'$ref': 'b'}}})
    for port in ('result', 'review'):
        tasks.append({'id': port, 'operator': 'get_area', 'depends_on': ['split'],
                      'params': {'input_gdf': {'$ref': 'split', 'port': port}}})
    outputs = GeoPythonWorkflowRunner().execute({'tasks': tasks}).all_results
    assert [f['properties']['id'] for f in json.loads(outputs['result'])['features']] == [0, 1, 3]
    review = json.loads(outputs['review'])['features']
    assert len(review) == 1 and review[0]['properties']['review_reason'] == 'missing_candidates'
    del tasks[4]['params']['evidence_b']
    assert execute_workflow({'tasks': tasks})['status'] == 'failed'
