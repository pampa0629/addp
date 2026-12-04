import importlib
import json
import shutil
base=importlib.import_module('scripts.test.online-hosted-raster-contour-gate_test')

class HostedApprovedHostedGateTest(base.HostedContourGateTest):
    prefix='line-density-weighted'
    family='raster'
    runtime_family='raster'

    def setUp(self):
        super().setUp()
        fixture=self.host.repository/'business/scripts/online-raster-line-density-weighted-fixture.py'
        fixture.write_text(fixture.read_text().replace("root/'line-density-weighted-","root/'raster-line-density-weighted-"))
        make=self.host.bin/'make';make.write_text(make.read_text().replace('ADDP_ONLINE_LINE_DENSITY_WEIGHTED_','ADDP_ONLINE_RASTER_LINE_DENSITY_WEIGHTED_'))
        self.host._write_repository_script('scripts/utils/online_raster_lineage.py', """
            import os,sys
            assert sys.argv[1:]==['prepare']
            assert os.environ['POSTGRES_DB']=='addp_online'
            with open(os.environ['ADDP_TEST_GATE_TRACE'],'a') as f:f.write('lineage-owner:prepare\\n')
            if os.environ.get('ADDP_TEST_OBSERVER_FAIL')=='1':sys.exit(1)
        """)
        import subprocess
        subprocess.run(['git','add','.'],cwd=self.host.repository,check=True)
        subprocess.run(['git','commit','-qm','owned lineage observer fixture'],cwd=self.host.repository,check=True)

    def test_observer_prepare_failure_cleans_before_business(self):
        result=self.run_gate(ADDP_TEST_OBSERVER_FAIL='1')
        self.assertNotEqual(result.returncode,0)
        trace=self.host.trace.read_text();self.assertIn('lineage-owner:prepare',trace)
        self.assertNotIn('make:test-online',trace);self.assertFalse(self.host.secrets.exists())

    def test_runtime_limits_match_docker_and_cgroup_before_business(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text()
        self.assertIn('docker-runtime-limits:4cpu/2gib/no-swap', trace)
        self.assertLess(trace.index('docker-runtime-limits:'), trace.index('make:test-online'))
        receipt = json.loads((self.host.artifacts / 'raster-runtime-limits.json').read_text())
        self.assertEqual(receipt, {
            'nano_cpus': 4_000_000_000,
            'memory_bytes': 2**31,
            'memory_with_swap_bytes': 2**31,
            'cgroup_cpu_max': '400000 100000',
            'cgroup_memory_max_bytes': 2**31,
            'cgroup_swap_max_bytes': 0,
        })

    def test_runtime_resource_mismatch_never_starts_business(self):
        invalid = (
            ('ADDP_TEST_RUNTIME_DOCKER_LIMITS', '[0,2147483648,2147483648]'),
            ('ADDP_TEST_RUNTIME_CPU_MAX', 'max 100000'),
            ('ADDP_TEST_RUNTIME_MEMORY_MAX', '1073741824'),
            ('ADDP_TEST_RUNTIME_SWAP_MAX', '1'),
        )
        for key, value in invalid:
            with self.subTest(key=key):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(**{key: value})
                self.assertNotEqual(result.returncode, 0, result.stderr + result.stdout)
                self.assertIn('Runtime resource limit mismatch', result.stdout + result.stderr)
                self.assertNotIn('make:test-online', self.host.trace.read_text())
                self.assertFalse(self.host.secrets.exists())
                shutil.rmtree(self.host.artifacts)

    def run_gate(self,check=False,**overrides):
        import subprocess
        try:return super().run_gate(check,**overrides)
        except subprocess.TimeoutExpired as error:
            trace=self.host.trace.read_text()if self.host.trace.exists()else'missing lifecycle trace'
            self.fail('Hosted simulation timed out at unchanged 60s limit: '+trace)
