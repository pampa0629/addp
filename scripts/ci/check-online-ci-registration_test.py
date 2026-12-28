import importlib.util
import re
import shutil
import subprocess
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path


SCRIPT = Path(__file__).with_name("check-online-ci-registration.py")
SPEC = importlib.util.spec_from_file_location("check_online_ci_registration", SCRIPT)
CHECK = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules[SPEC.name] = CHECK
SPEC.loader.exec_module(CHECK)


class OnlineCIRegistrationTest(unittest.TestCase):
    def test_hosted_database_preparation_covers_every_registered_lifecycle(self):
        for gate in (SCRIPT.parents[2] / "scripts/test").glob("online-hosted-*-gate.sh"):
            with self.subTest(gate=gate.name):
                source = gate.read_text()
                if gate.name == "online-hosted-redis-core-gate.sh":
                    self.assertIn('== "$PINNED"', source)
                    continue
                delegate = re.search(
                    r'(?m)^exec bash "\$SCRIPT_DIR/(online-hosted-[a-z0-9-]+-gate\.sh)" --[a-z0-9-]+ "\$@"$',
                    source,
                )
                if delegate:
                    lifecycle = gate.with_name(delegate[1])
                    self.assertTrue(lifecycle.is_file() and lifecycle != gate)
                    source = lifecycle.read_text()
                self.assertIn("infra_owned=1", source)
                first_up = source.split("infra_owned=1", 1)[1].lstrip().splitlines()[0]
                if "HARNESS=" in source:
                    self.assertEqual(first_up, "hosted_start_selected_platform_infra")
                    self.assertIn("hosted_prepare_selected_native_database", source)
                else:
                    self.assertEqual(first_up.split()[0], "hosted_start_platform_infra")
                    self.assertRegex(source, r"(?m)^ *(?:run_logged )?hosted_(?:start_native_modules|prepare_native_targets|prepare_(?:native|compose)_database) ")

    @staticmethod
    def contract_mutations(cases):
        """Mutate required Make edges and required test definitions at their owners."""
        for relative, fragment, *tail in cases:
            if relative == "Makefile":
                owner = re.fullmatch(r"\s*@?\$\(MAKE\)\s+(test-[a-z0-9-]+)\s*", fragment)
                if owner:
                    fragment = owner.group(1)
                elif re.fullmatch(r"test_[a-zA-Z0-9_]+", fragment):
                    relative = "scripts/ci/check-online-ci-registration_test.py"
            yield (relative, fragment, *tail)

    @classmethod
    def contract_mutation_requirements(cls, requirements):
        result = {}
        for relative, fragment in cls.contract_mutations(
                (relative, fragment) for relative, fragments in requirements.items() for fragment in fragments):
            result.setdefault(relative, []).append(fragment)
        return result

    def test_catalog_overview_requires_cleanup_permissions_and_browser_contract(self):
        source = SCRIPT.parents[2]
        paths = ("scripts/test/online-hosted-catalog-domain-gate.sh", "scripts/test/catalog-domain-overview-online.py",
                 "scripts/test/catalog-domain-overview-online_test.py", "console/frontend/e2e/catalog-domain-overview.spec.js", "Makefile", ".github/workflows/online-t4-gates.yml", "scripts/test/online-host-gate.sh")
        for relative in paths:
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        registered = {"catalog-domain-overview"}
        CHECK.validate_catalog_domain_overview_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "-model -catalog -quality"),
                                   (paths[1], "reference_element_unchanged"),
                                   (paths[2], "test_cleanup_attempts_all_exact_resources_and_reports_failure"),
                                   (paths[3], "catalog-domain-overview"),
                                   (paths[4], "test-catalog-domain-online-runner"))):
            target = self.repository / relative
            original = target.read_text()
            target.write_text(original.replace(fragment, "omitted"))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_catalog_domain_overview_profile(self.repository, registered)
            target.write_text(original)

    def test_disk_pressure_requires_owned_ext4_exact_rejection_recovery_and_cleanup(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'Makefile',
                 'scripts/test/online-hosted-raster-disk-pressure-gate.sh',
                 'scripts/test/raster-disk-pressure-online.py', 'business/scripts/online-raster-disk-pressure-fixture.py',
                 'engines/geopython-workflow/test_online_disk_pressure_fixture.py',
                 'scripts/utils/online_raster_lineage.py', 'system/backend/cmd/online-test-fixture/main.go')
        for relative in paths:
            target = self.repository/relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source/relative, target)
        registered = {'raster-disk-pressure'}
        CHECK.validate_raster_disk_pressure_profile(self.repository, registered)
        mutations = ((paths[0], "inputs.suite != 'raster-disk-pressure'"),
            (paths[0], 'nfs-kernel-server nfs-common e2fsprogs util-linux'),
            (paths[3], '--suite raster-disk-pressure'), (paths[3], 'TMPDIR=/raster-pressure-tmp'),
            (paths[3], 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'), (paths[4], 'raster.strict_sizes'),
            (paths[1], 'ADDP_ONLINE_DISK_PRESSURE_DEADLINE'), (paths[3], 'online_raster_lineage.py prepare'),
            (paths[4], 'wait_for_meta_scan(initializer'), (paths[4], 'metadata.cleanup()'),
            (paths[7], "'raster-disk-pressure': 'disk-pressure-lineage'"),
            (paths[4], 'capacity.validate_scan'), (paths[4], 'SubmittedLanguageClient'),
            (paths[4], 'product Runtime or master/worker restarted'), (paths[4], 'pending_bytes'), (paths[4], 'workflow_sha256'),
            (paths[5], 'refusing foreign loop cleanup'), (paths[5], 'nodiscard,lazy_itable_init=0'), (paths[5], 'loop_detached'),
            (paths[5], 'info.st_size != IMAGE_BYTES or allocated < IMAGE_BYTES'),
            (paths[5], 'allocation_after_preallocation'), (paths[5], 'allocation_after_mount'),
            (paths[5], 'np.array_equal(band.ReadAsArray(), expected, equal_nan=True)'),
            (paths[6], 'test_pressure_native_exact_phase_rejection_and_same_process_recovery'))
        for relative, fragment in self.contract_mutations(mutations):
            target = self.repository/relative; original = target.read_text()
            target.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_disk_pressure_profile(self.repository, registered)
            target.write_text(original)

    def test_workflow_runtime_health_requires_manual_hosted_lifecycle_and_regressions(self):
        source = SCRIPT.parents[2]
        paths = ("Makefile", "scripts/test/online-host-gate.sh", ".github/workflows/online-t4-gates.yml",
                 "scripts/test/workflow-runtime-health-recovery-online.py", "scripts/test/workflow-runtime-health-recovery-online_test.py",
                 "scripts/test/workflow-runtime-health-tool.py", "scripts/test/online-hosted-workflow-health-gate.sh",
                 "scripts/test/online-hosted-workflow-health-gate_test.py")
        for relative in paths:
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        registered = {"workflow-runtime-health-recovery"}
        CHECK.validate_workflow_runtime_health_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "test-workflow-runtime-health-online-runner"),
                                   (paths[0], "WorkflowRuntimeHealth"),
                                   (paths[2], "inputs.suite != 'workflow-runtime-health-recovery'"),
                                   (paths[6], "workflow-runtime-health-recovery-online.py --restore-only"),
                                   (paths[6], "--suite workflow-runtime-health-recovery"),
                                   (paths[6], "workflow-runtime-health-recovery-online.py --assert-empty"),
                                   (paths[3], '"startup_cycles": startup_cycles'),
                                   (paths[4], "test_startup_recovery_uses_only_automatic_registration_and_periodic_observation"))):
            target = self.repository / relative
            original = target.read_text()
            target.write_text(original.replace(fragment, "omitted"))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_workflow_runtime_health_profile(self.repository, registered)
            target.write_text(original)
        host = self.repository / paths[1]
        host.write_text(host.read_text() + "\n# workflow-runtime-health-recovery\n")
        with self.assertRaises(CHECK.RegistrationError):
            CHECK.validate_workflow_runtime_health_profile(self.repository, registered)

    def test_administrator_governance_requires_manual_isolated_profile(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'Makefile',
                 'scripts/test/online-hosted-administrator-governance-gate.sh',
                 'scripts/test/platform-administrator-governance-online.py',
                 'scripts/test/platform-administrator-governance-online_test.py',
                 'scripts/test/online-hosted-administrator-governance-gate_test.py',
                 'system/backend/cmd/online-test-fixture/administrator_governance.go',
                 'system/backend/cmd/online-test-fixture/administrator_governance_test.go',
                 'console/frontend/e2e/online/platform-administrator-governance.spec.js',
                 'system/backend/cmd/iam-recovery/main.go', 'system/backend/cmd/iam-bootstrap/main.go')
        for relative in paths:
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        registered = {'platform-administrator-governance'}
        CHECK.validate_administrator_governance_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite != 'platform-administrator-governance'"),
                                   (paths[0], "if: github.event_name == 'workflow_dispatch' && inputs.suite == 'platform-administrator-governance'"),
                                   (paths[1], 'test-platform-administrator-online-runner'),
                                   (paths[2], 'source "$ROOT_DIR/scripts/utils/hosted-online.sh"'),
                                   (paths[2], '--suite platform-administrator-governance'),
                                   (paths[2], 'make build-iam-recovery build-iam-bootstrap GOOS=linux GOARCH=amd64 OUT_DIR=dist BUILD_TYPE=release'))):
            target = self.repository / relative; original = target.read_text()
            target.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_administrator_governance_profile(self.repository, registered)
            target.write_text(original)

    def test_vector_zonal_requires_manual_nfs_complete_gpkg_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-vector-zonal-statistics-gate.sh','scripts/test/vector-zonal-statistics-persistence-online.py',
            'business/scripts/online-vector-zonal-statistics-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_raster_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'vector-zonal-statistics-persistence'}
        CHECK.validate_vector_zonal_statistics_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'vector-zonal-statistics-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-vector-zonal-statistics-online-runner'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'triggered_by'),
                (paths[4],'validate_item'),(paths[4],'complete_geometry_attributes_statistics_verified'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_rows'),(paths[6],'root_squash'),(paths[7],'test_vector_zonal_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_statistics_profile(self.repository,registered)
            target.write_text(original)

    def test_proximity_requires_manual_nfs_identity_exact_distances_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-proximity-gate.sh','scripts/test/raster-proximity-persistence-online.py',
            'business/scripts/online-raster-proximity-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_raster_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-proximity-persistence'}
        CHECK.validate_raster_proximity_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-proximity-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-proximity-online-runner'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'triggered_by'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[6],'root_squash'),(paths[7],'test_proximity_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_proximity_profile(self.repository,registered)
            target.write_text(original)

    def test_focal_mode_requires_manual_nfs_exact_integer_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-focal-mode-gate.sh','scripts/test/raster-focal-mode-persistence-online.py',
            'business/scripts/online-raster-focal-mode-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_focal_mode_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-focal-mode-persistence'}
        CHECK.validate_raster_focal_mode_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-focal-mode-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-focal-mode-online-runner'),(paths[2],'test_online_focal_mode_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'triggered_by'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'Counter'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'exact_integer_pixels_verified'),(paths[6],'root_squash'),(paths[7],'test_focal_mode_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_mode_profile(self.repository,registered)
            target.write_text(original)

    def test_boundary_clean_requires_manual_nfs_exact_integer_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-boundary-clean-gate.sh','scripts/test/raster-boundary-clean-persistence-online.py',
            'business/scripts/online-raster-boundary-clean-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_boundary_clean_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-boundary-clean-persistence'}
        CHECK.validate_raster_boundary_clean_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-boundary-clean-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-boundary-clean-online-runner'),(paths[2],'test_online_boundary_clean_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'Counter'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'exact_integer_pixels_verified'),(paths[4],'source_edges(client'),(paths[5],'empty-clean.cog.tif'),(paths[6],'root_squash'),(paths[7],'test_boundary_clean_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_boundary_clean_profile(self.repository,registered)
            target.write_text(original)

    def test_thin_requires_manual_nfs_exact_integer_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-thin-gate.sh','scripts/test/raster-thin-persistence-online.py',
            'business/scripts/online-raster-thin-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_thin_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-thin-persistence'}
        CHECK.validate_raster_thin_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-thin-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-thin-online-runner'),(paths[2],'test_online_thin_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'adjacent_a'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'exact_integer_pixels_verified'),(paths[4],'source_edges(client'),(paths[4],'binary_skeleton_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'foreground_value'),(paths[5],'empty-thin.cog.tif'),(paths[6],'root_squash'),(paths[7],'test_thin_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_thin_profile(self.repository,registered)
            target.write_text(original)

    def test_fill_depressions_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-fill-depressions-gate.sh','scripts/test/raster-fill-depressions-persistence-online.py',
            'business/scripts/online-raster-fill-depressions-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_fill_depressions_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-fill-depressions-persistence'}
        CHECK.validate_raster_fill_depressions_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-fill-depressions-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-fill-depressions-online-runner'),(paths[2],'test_online_fill_depressions_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'raw_filled_pixels'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'unit_metres_verified'),(paths[4],'source_edges(client'),(paths[4],'depression_fill_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[5],'empty-filled.cog.tif'),(paths[6],'root_squash'),(paths[7],'test_fill_depressions_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_fill_depressions_profile(self.repository,registered)
            target.write_text(original)

    def test_flow_direction_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-flow-direction-d8-gate.sh','scripts/test/raster-flow-direction-d8-persistence-online.py',
            'business/scripts/online-raster-flow-direction-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_flow_direction_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-flow-direction-d8-persistence'}
        CHECK.validate_raster_flow_direction_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-flow-direction-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-flow-direction-d8-online-runner'),(paths[2],'test_online_flow_direction_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'routing_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'direction_unit_cleared'),(paths[4],'source_edges(client'),(paths[4],'shortest_flat_paths_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'acyclic_verified'),(paths[4],'final_open_outlets_verified'),(paths[5],'empty-direction.cog.tif'),(paths[6],'root_squash'),(paths[7],'test_flow_direction_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_flow_direction_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_flow_accumulation_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-flow-accumulation-d8-gate.sh','scripts/test/raster-flow-accumulation-d8-persistence-online.py',
            'business/scripts/online-raster-flow-accumulation-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_flow_accumulation_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-flow-accumulation-d8-persistence'}
        CHECK.validate_raster_flow_accumulation_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-flow-accumulation-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-flow-accumulation-d8-online-runner'),(paths[2],'test_online_flow_accumulation_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'conservation_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'count_unit_cleared'),(paths[4],'source_edges(client'),(paths[4],'terminal_conservation_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'counts_exclude_self'),(paths[5],'empty-accumulation.cog.tif'),(paths[6],'root_squash'),(paths[7],'test_flow_accumulation_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_flow_accumulation_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_drainage_basins_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-drainage-basins-d8-gate.sh','scripts/test/raster-drainage-basins-d8-persistence-online.py',
            'business/scripts/online-raster-drainage-basins-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_drainage_basins_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-drainage-basins-d8-persistence'}
        CHECK.validate_raster_drainage_basins_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-drainage-basins-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-drainage-basins-d8-online-runner'),(paths[2],'test_online_drainage_basins_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'basin_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'basin_conservation_verified'),(paths[4],'basin_unit_cleared'),(paths[4],'source_edges(client'),(paths[4],'outlet_order_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'unique_membership_verified'),(paths[5],'empty-basins.cog.tif'),(paths[6],'root_squash'),(paths[7],'test_drainage_basins_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_drainage_basins_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_flow_length_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-flow-length-d8-gate.sh','scripts/test/raster-flow-length-d8-persistence-online.py',
            'business/scripts/online-raster-flow-length-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_flow_length_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-flow-length-d8-persistence'}
        CHECK.validate_raster_flow_length_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-flow-length-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-flow-length-d8-online-runner'),(paths[2],'test_online_flow_length_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'online_raster_lineage.py prepare'),(paths[3],'--suite raster-sample-points-persistence'),
                (paths[4],'pub.revoke(key)'),(paths[4],'pub.manual_second'),(paths[4],'pub.close()'),
                (paths[4],'lineage.read_d8_admission'),(paths[4],'localized_message_matches'),
                (paths[5],'run_private_publication_oracle'),(paths[5],'publication=True'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned, output_scan, identifier'),
                (paths[4],"'operator':'raster_flow_length_d8'"),(paths[4],"'method':'downstream'"),(paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'pub.check_scan_inventory'),
                (paths[5],'expected_pixels'),(paths[5],'distance_evidence'),(paths[5],'np.allclose(actual,expected,rtol=RTOL,atol=ATOL,equal_nan=True)'),(paths[4],'metre_unit_verified'),(paths[4],'source_edges(client'),(paths[4],'centre_steps_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'terminals_zero'),(paths[5],'empty-length.cog.tif'),(paths[5],'feet-length.cog.tif'),(paths[5],'survey-feet-length.cog.tif'),(paths[5],'SOURCE_UNITS'),(paths[4],'fixture.artifact_expectation(case)'),(paths[6],'root_squash'),(paths[7],'test_flow_length_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_flow_length_d8_profile(self.repository,registered)
            target.write_text(original)

        gate=self.repository/paths[3]
        gate.write_text(gate.read_text()+'\n--mount private\n')
        with self.assertRaises(CHECK.RegistrationError):
            CHECK.validate_raster_flow_length_d8_profile(self.repository,registered)

    def test_flow_accumulation_area_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-flow-accumulation-area-d8-gate.sh','scripts/test/raster-flow-accumulation-area-d8-persistence-online.py',
            'business/scripts/online-raster-flow-accumulation-area-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_flow_accumulation_area_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-flow-accumulation-area-d8-persistence'}
        CHECK.validate_raster_flow_accumulation_area_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-flow-accumulation-area-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-flow-accumulation-area-d8-online-runner'),(paths[2],'test_online_flow_accumulation_area_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),(paths[3],'--suite raster-flow-accumulation-area-d8-persistence'),(paths[3],'online_raster_lineage.py prepare'),(paths[4],'view.source_scan_client'),(paths[4],'view.collect_public_lineage'),(paths[4],'ADDP_ONLINE_FLOW_ACCUMULATION_AREA_D8_DEADLINE'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'measure_evidence'),(paths[5],'np.allclose(actual,expected,rtol=RTOL,atol=ATOL,equal_nan=True)'),(paths[4],'count_control_equivalence_verified'),(paths[4],'nearest_overviews_verified'),(paths[5],'default-count.cog.tif'),(paths[5],'explicit-count.cog.tif'),(paths[4],'measure_unit_verified'),(paths[4],'source_edges(client'),(paths[4],'independent_measure_oracle_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'isolated_terminal_self_verified'),(paths[5],'empty-area.cog.tif'),(paths[5],'feet-area.cog.tif'),(paths[5],'survey-feet-area.cog.tif'),(paths[5],'SOURCE_UNITS'),(paths[4],'fixture.artifact_expectation(name)'),(paths[6],'root_squash'),(paths[7],'test_flow_accumulation_area_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_flow_accumulation_area_d8_profile(self.repository,registered)
            target.write_text(original)


    def test_distance_to_stream_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        required = {
            'scripts/test/online-hosted-raster-distance-to-stream-d8-gate.sh': (
                'source "$ROOT_DIR/scripts/utils/hosted-online.sh"',
                'start_online_geopython_runtime',
                '--mount',
                '--suite raster-distance-to-stream-d8-persistence', 'online_raster_lineage.py prepare',
                '--wait-protection-owners develop,manager',
                'online-raster-distance-to-stream-d8-fixture.py stop',
                'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN',
                'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600',
            ),
            'scripts/test/raster-distance-to-stream-d8-persistence-online.py': (
                'raster.validate_identity',
                'raster.EDITOR_PERMISSIONS',
                'fixture.SOURCES',
                'validate_scan(scanned,scan,identifier',
                'raster.strict_sizes',
                'raster.validate_target_item',
                'fixture.artifact_expectation(name)',
                'view.collect_public_lineage', 'view.source_scan_client', 'view.check_scan_inventory', 'ADDP_ONLINE_DISTANCE_TO_STREAM_D8_DEADLINE',
                'scan_ids(client)!=before_scans',
                'source_edges(client',
                'rasterize.check_physical(native,previous)',
                'for name in fixture.TARGETS',
                'for problem in FAILURES',
                "for language in ('zh-cn','en')",
                'SubmittedLanguageClient',
                'invalid_diagnostic',
                'case_inputs(name)',
                'stream_raster',
                'stream_band',
                'elevation_unit',
                'first_hit_verified',
                'unreachable_nodata_verified',
                'river_zero_verified',
                'metre_unit_verified',
                'nearest_overviews_verified',
                'archived_sources',
                'archived_cogs',
                'original source or COG archive size or SHA-256 differs',
            ),
            'business/scripts/online-raster-distance-to-stream-d8-fixture.py': (
                'NFSExport',
                'owned_root',
                'expected_pixels',
                'walked_paths',
                'distance_evidence',
                'SOURCE_UNITS',
                'empty.cog.tif',
                'invalid.cog.tif',
                'feet.cog.tif',
                'survey-feet.cog.tif',
                'np.allclose(actual,expected,rtol=RTOL,atol=ATOL,equal_nan=True)',
                'source file changed',
                'runtime_workspaces_removed',
                'GDAL_TIFF_INTERNAL_MASK',
                'full_check=True',
                'archive_files(source',
                'archived bytes differ from independently verified file',
            ),
            'scripts/utils/online_nfs_fixture.py': (
                'root_squash',
                'nfs_export_removed',
                'owned_root',
            ),
            'engines/geopython-workflow/test_online_distance_to_stream_d8_fixture.py': (
                'test_distance_to_stream_d8_persistence_real_gdal_eight_cog_chains_and_complete_pixels',
                'test_distance_to_stream_d8_persistence_oracle_rejects_corruption',
                'test_distance_to_stream_d8_persistence_twenty_four_failures_no_publication',
            ),
            'Makefile': (
                'test-raster-distance-to-stream-d8-online-runner',
                'test_online_distance_to_stream_d8_fixture.py',
                'scripts/test/raster-distance-to-stream-d8-persistence-online_test.py',
                'scripts/test/online-raster-distance-to-stream-d8-fixture_test.py',
                'scripts/test/online-hosted-raster-distance-to-stream-d8-gate_test.py',
                'test-raster-distance-to-stream-d8-preparation', 'RasterHostedSourcePreparation/raster-distance-to-stream-d8-persistence', 'test_distance_to_stream_d8_requires_manual_nfs_full_pixels_and_regressions',
            ),
        }
        extras=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py')
        for relative in (*extras,*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-distance-to-stream-d8-persistence'}
        CHECK.validate_raster_distance_to_stream_d8_profile(self.repository,registered)
        fragments=[(extras[0],"inputs.suite != 'raster-distance-to-stream-d8-persistence'"),(extras[0],'nfs-kernel-server nfs-common')]
        fragments.extend((p,fragment) for p,values in required.items() for fragment in values)
        for relative,fragment in self.contract_mutations(fragments):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_distance_to_stream_d8_profile(self.repository,registered)
            target.write_text(original)


    def test_curvature_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        required={
            '.github/workflows/online-t4-gates.yml':("inputs.suite != 'raster-curvature-persistence'","if: github.event_name == 'workflow_dispatch' && inputs.suite == 'raster-curvature-persistence'"),
            'scripts/test/online-hosted-raster-curvature-gate.sh':('ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600','--suite raster-workflow','--mount','online-raster-curvature-fixture.py stop'),
            'scripts/test/raster-curvature-persistence-online.py':('raster.strict_sizes','raster.EDITOR_PERMISSIONS','case_inputs(name)','SubmittedLanguageClient','overview_count','query language rewrote stored failure'),
            'business/scripts/online-raster-curvature-fixture.py':('np.linalg.lstsq','np.linalg.solve','GDAL_TIFF_INTERNAL_MASK','small.cog.tif','1/metre','source file changed','full_check=True'),
            'engines/geopython-workflow/test_online_curvature_fixture.py':('test_curvature_persistence_real_gdal_eight_cog_chains_and_complete_pixels','test_curvature_persistence_twenty_four_failures_no_publication','forced_centre'),
            'Makefile':('test_online_curvature_fixture.py','test-raster-curvature-online-runner','scripts/test/raster-curvature-persistence-online_test.py','test_curvature_requires_manual_nfs_full_pixels_and_regressions')}
        for relative in ('scripts/test/online-gate.py',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_curvature_profile(self.repository,{'raster-curvature-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_curvature_profile(self.repository,{'raster-curvature-persistence'})
                target.write_text(original)

    def test_cut_fill_requires_manual_nfs_complete_csv_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'.github/workflows/online-t4-gates.yml': ("inputs.suite != 'raster-cut-fill-persistence'",
                                           "if: github.event_name == 'workflow_dispatch' && inputs.suite == 'raster-cut-fill-persistence'"),
 'scripts/test/online-hosted-raster-cut-fill-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"',
                                                        'start_online_geopython_runtime',
                                                        '--mount',
                                                        '--suite raster-workflow',
                                                        '--wait-protection-owners develop,manager',
                                                        'online-raster-cut-fill-fixture.py stop',
                                                        'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN',
                                                        'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),
 'scripts/test/raster-cut-fill-persistence-online.py': ('raster.validate_identity',
                                                        'raster.EDITOR_PERMISSIONS',
                                                        'validate_scan(scanned,scan,identifier',
                                                        'validate_success(execution,bindings,target)',
                                                        'expected_lineage',
                                                        'input.before',
                                                        'input.after',
                                                        'output.save',
                                                        'lineage_observer.validate(facts,expected,public=True)',
                                                        'record_lineage',
                                                        'verify_lineage_archive',
                                                        'lineage_observer.collect',
                                                        'lineage_observer.verify_archive',
                                                        'validate_preview',
                                                        'validate_item',
                                                        'raster.wait_lineage',
                                                        'scan_ids(client)!=before_scans',
                                                        'source_edges(client',
                                                        'rasterize.check_physical(native,previous)',
                                                        'for name in fixture.TARGETS',
                                                        'for problem in FAILURES',
                                                        "for language in ('zh-cn','en')",
                                                        'SubmittedLanguageClient',
                                                        'invalid_diagnostic',
                                                        'case_inputs(name)',
                                                        'raster_cut_fill',
                                                        'after_elevation_unit',
                                                        'archive_csv',
                                                        'cut-fill-csv-manifest.json',
                                                        'csv_base64',
                                                        'previous archived CSV changed',
                                                        'query language rewrote stored failure'),
 'scripts/test/raster-cut-fill-persistence-online_test.py': ('test_node_ports_bind_roles_independent_of_task_and_fact_array_order',
                                                                'test_role_swaps_duplicate_missing_and_extra_ports_or_relations_fail_closed',
                                                                'test_failure_freezes_closed_actual_and_expected_facts_before_rejection',
                                                                'test_lineage_evidence_is_immutable_and_rejects_symlinks_or_extra_inventory'),
 'business/scripts/online-raster-cut-fill-fixture.py': ('NFSExport',
                                                        'owned_root',
                                                        'expected_row',
                                                        'Counter',
                                                        'context.prec=200',
                                                        'range(35)',
                                                        'independent_decimal_oracle_verified',
                                                        'count_and_area_conservation_verified',
                                                        'nonnegative_gross_and_net_difference_verified',
                                                        'parse_csv',
                                                        'csv_base64',
                                                        'source file changed',
                                                        'runtime_workspaces_removed',
                                                        'GDAL_TIFF_INTERNAL_MASK'),
 'engines/geopython-workflow/test_online_cut_fill_fixture.py': ('test_cut_fill_persistence_real_gdal_twelve_csv_chains_complete_oracle_and_original_bytes',
                                                                'test_cut_fill_persistence_thirty_six_exact_failures_no_publication',
                                                                'test_cut_fill_persistence_oracle_rejects_csv_corruption',
                                                                'one_ulp',
                                                                'test_cut_fill_persistence_worker_runs_from_stdin_without_repository_imports'),
 'Makefile': ('test-raster-cut-fill-online-runner',
              'scripts/test/raster-cut-fill-persistence-online_test.py',
              'scripts/test/online-raster-cut-fill-fixture_test.py',
              'scripts/test/online-hosted-raster-cut-fill-gate_test.py',
              'test_cut_fill_requires_manual_nfs_complete_csv_archive_and_regressions')}
        for relative in ('scripts/test/online-gate.py',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_cut_fill(self.repository,{'raster-cut-fill-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_cut_fill(self.repository,{'raster-cut-fill-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-cut-fill-fixture.py';original=target.read_text();target.write_text(original.replace("'mixed.csv':", "'removed.csv':",1).replace("'reversed.csv':('after.tif','before.tif','metre','metre','direct'),",''))
        with self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_cut_fill(self.repository,{'raster-cut-fill-persistence'})
        target.write_text(original)


    def test_surface_area_requires_manual_nfs_complete_csv_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-surface-area-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-surface-area-persistence', '--wait-protection-owners develop,manager', 'online-raster-surface-area-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'), 'scripts/test/raster-surface-area-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'view.source_scan_client', 'view.check_scan_inventory', 'ADDP_ONLINE_SURFACE_AREA_DEADLINE', 'view.collect_public_lineage', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_surface_area', 'input.source', 'output.save', 'archived_csv', 'query language rewrote stored failure', 'CSV physical/Meta sizes must be equal positive integers', 'all 48 calls and 510 full actual CSV checks are required', 'physical_verification_calls', 'full_target_checks', 'previous CSV manifest changed', 'previous CSV manifest inventory differs', 'archived CSV has no original manifest', 'exact contracted serialized preview row differs', 'preview_serialized_row'), 'business/scripts/online-raster-surface-area-fixture.py': ('NFSExport', 'owned_root', 'expected_row', 'context.prec=200', 'cross=[u[1]*v[2]-u[2]*v[1]', 'min(ad,bc)', 'max(ad,bc)', 'low+=', 'high+=', 'mean=(low+high)/2', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'csv_base64', 'complete_table_verified', 'dual_diagonal_and_centre_domain_verified', 'source_measurement_geometry_verified', 'value!=target', 'float(value)', 'int64.csv', 'uint64.csv', 'single.csv', "(spec['width']-1)*(spec['height']-1)", 'double_precision=15', 'preview_serialized_row', 'quads=Counter()', 'anchors='), 'engines/geopython-workflow/test_online_surface_area_fixture.py': ('test_surface_area_persistence_real_gdal_twelve_csv_chains_complete_oracle_and_original_bytes', 'test_surface_area_persistence_thirty_six_exact_failures_no_publication', 'test_surface_area_persistence_oracle_rejects_csv_corruption', 'one_ulp', 'test_surface_area_persistence_independent_full_scalar_four_corner_count', 'test_surface_area_persistence_worker_runs_from_stdin_without_repository_imports', 'test_surface_area_independent_csv_oracle_rejects_wrong_semantics', 'half', 'one_diagonal', 'frame_area', 'test_surface_area_original_csv_manifest_never_silently_repaired', 'scene.validate_preview', 'test_surface_area_host_oracle_requires_no_numpy_pandas_or_gdal'), 'Makefile': ('test-raster-surface-area-online-runner', 'scripts/test/raster-surface-area-persistence-online_test.py', 'scripts/test/online-raster-surface-area-fixture_test.py', 'scripts/test/online-hosted-raster-surface-area-gate_test.py', 'test-raster-surface-area-preparation', 'RasterHostedSourcePreparation/raster-surface-area-persistence', 'test_surface_area_requires_manual_nfs_complete_csv_archive_and_regressions'), 'scripts/test/raster-surface-area-persistence-online_test.py': ('test_twelve_exact_dags_one_actual_source_bands_units_and_existing_save', 'test_complete_matrix_exact_current_scan_lineage_and_original_csv_archive', 'physical_verification_calls', 'full_target_checks', 'test_identity_size_and_failure_publication_are_fail_closed', 'test_previous_physical_or_archive_bytes_cannot_change')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_surface_area(self.repository,{'raster-surface-area-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_surface_area(self.repository,{'raster-surface-area-persistence'})
                target.write_text(original)
        for relative,fragment in self.contract_mutations([('business/scripts/online-raster-surface-area-fixture.py',"'mixed.csv':"),('scripts/test/raster-surface-area-persistence-online.py',"'width_one'")]):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original);target.write_text(original.replace(fragment,"'removed.csv':"if fragment.endswith(':')else"'removed'",1))
            with self.subTest(matrix=relative),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_surface_area(self.repository,{'raster-surface-area-persistence'})
            target.write_text(original)


    @staticmethod
    def slope_orthogonal_source_steps():
        workflow=(SCRIPT.parents[2]/'.github/workflows/online-t4-gates.yml').read_text()
        job=re.search(r'(?ms)^  raster-slope-orthogonal-hosted-t4:\n(.*?)(?=^  [a-z][a-z0-9-]*:\n|\Z)',workflow)[1]
        steps={}
        for name,body in re.findall(r'(?ms)^      - name: ([^\n]+)\n(.*?)(?=^      - name: |\Z)',job):
            run=re.search(r'(?ms)^        run: \|\n(.*)',body)
            if run:steps[name]=textwrap.dedent(run[1])
        return steps

    def test_slope_orthogonal_source_sha_rejects_empty_short_uppercase_and_ref(self):
        import os
        script=self.slope_orthogonal_source_steps()['Validate requested orthogonal slope source commit']
        for source,accepted in (('',False),('d240f16bc',False),('A'*40,False),('a'*39,False),
            ('a'*41,False),('refs/heads/main',False),('a'*40+'\n',False),
            ('$(echo unsafe)',False),('d240f16bc9c8838d38f803b8b07fdb488fa0de89',True)):
            result=subprocess.run(['bash','-euc',script],env={**os.environ,'SOURCE_COMMIT':source},capture_output=True,text=True)
            with self.subTest(source=source):self.assertEqual(result.returncode==0,accepted,result.stderr)

    def test_slope_orthogonal_checkout_and_ancestry_fail_before_business(self):
        import os
        script=self.slope_orthogonal_source_steps()['Verify orthogonal slope source ancestry']
        with tempfile.TemporaryDirectory()as directory:
            repo=Path(directory)
            def git(*args):return subprocess.check_output(['git',*args],cwd=repo,stderr=subprocess.DEVNULL).decode().strip()
            git('init','--initial-branch=main');git('config','user.name','source-contract');git('config','user.email','source-contract@example.invalid')
            git('commit','--allow-empty','-m','source');source=git('rev-parse','HEAD')
            git('commit','--allow-empty','-m','dispatch');dispatch=git('rev-parse','HEAD')
            tree=git('rev-parse','HEAD^{tree}');foreign=git('commit-tree',tree,'-m','unrelated source')
            for selected,head,planned,accepted in ((source,source,dispatch,True),(dispatch,source,dispatch,False),
                (foreign,foreign,dispatch,False),(source,source,foreign,False)):
                git('checkout','--detach',head)
                result=subprocess.run(['bash','-euc',script],cwd=repo,env={**os.environ,'SOURCE_COMMIT':selected,'DISPATCH_COMMIT':planned},capture_output=True,text=True)
                with self.subTest(selected=selected,head=head,dispatch=planned):
                    self.assertEqual(result.returncode==0,accepted,result.stderr)
                    if accepted:self.assertIn(f'source commit={selected}; dispatch commit={planned}',result.stdout)

    def test_slope_orthogonal_requires_manual_fixed_slope_matrix(self):
        source=SCRIPT.parents[2]
        paths=('Makefile','.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py',
            'scripts/test/online-hosted-raster-slope-orthogonal-gate.sh',
            'business/scripts/online-raster-slope-orthogonal-fixture.py',
            'scripts/test/raster-slope-orthogonal-persistence-online.py',
            'scripts/test/raster-viewshed-persistence-online.py',
            'scripts/utils/online_raster_lineage.py',
            'engines/geopython-workflow/test_online_slope_orthogonal_fixture.py',
            'system/backend/cmd/online-test-fixture/main.go','system/backend/cmd/online-test-fixture/main_test.go')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        extra=self.repository/'scripts/test/raster-sight-orthogonal-persistence-online.py';shutil.copy2(source/'scripts/test/raster-sight-orthogonal-persistence-online.py',extra)
        registered={'raster-slope-orthogonal-persistence'}
        CHECK.validate_raster_slope_orthogonal(self.repository,registered)
        for relative,fragment in ((paths[0],'test_online_slope_orthogonal_fixture.py'),
            (paths[1],"inputs.suite != 'raster-slope-orthogonal-persistence'"),
            (paths[1],'      slope_orthogonal_source_commit:\n'),
            (paths[1],'[[ "$SOURCE_COMMIT" =~ ^[0-9a-f]{40}$ ]]'),
            (paths[1],'ref: ${{ inputs.slope_orthogonal_source_commit }}'),
            (paths[1],'[ "$(git rev-parse HEAD)" = "$SOURCE_COMMIT" ]'),
            (paths[1],'git merge-base --is-ancestor "$SOURCE_COMMIT" "$DISPATCH_COMMIT"'),
            (paths[1],"printf 'Orthogonal slope source commit=%s; dispatch commit=%s"),
            (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),
            (paths[3],'--suite raster-slope-orthogonal-persistence'),
            (paths[5],'source_scan_client=orth.source_scan_client'),(paths[5],'check_scan_inventory=orth.check_scan_inventory'),
            (paths[4],"'north','rotated','quarter-turn','half-turn'"),
            (paths[5],'COUNTS=(16,36,712,53)'),(paths[5],'raster.strict_sizes'),
            (paths[6],'profile.validate_persisted'),(paths[6],'lineage.verify_archive'),
            (paths[7],"'raster-slope-orthogonal-persistence': 'slope-orthogonal-lineage'"),
            (paths[8],'checks==712'),
            (paths[9],'case \"raster-slope-orthogonal-persistence\", \"raster-sight-orthogonal-persistence\", \"sql-pool-consumer-flow\", \"transfer-continuous-events\", \"metric-service-revision-lifecycle\":'),
            (paths[10],'TestSlopeOrthogonalPreparationKeepsConsumerTwelveAndSeparateThirteen')):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original)
            target.write_text(original.replace(fragment,''if relative==paths[4]else'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_slope_orthogonal(self.repository,registered)
            target.write_text(original)

    @staticmethod
    def orthogonal_source_steps():
        workflow=(SCRIPT.parents[2]/'.github/workflows/online-t4-gates.yml').read_text()
        job=re.search(r'(?ms)^  raster-sight-orthogonal-hosted-t4:\n(.*?)(?=^  [a-z][a-z0-9-]*:\n|\Z)',workflow)[1]
        steps={}
        for name,body in re.findall(r'(?ms)^      - name: ([^\n]+)\n(.*?)(?=^      - name: |\Z)',job):
            run=re.search(r'(?ms)^        run: \|\n(.*)',body)
            if run:steps[name]=textwrap.dedent(run[1])
        return steps

    def test_sight_orthogonal_source_sha_rejects_empty_short_uppercase_and_ref(self):
        import os
        script=self.orthogonal_source_steps()['Validate requested orthogonal sight source commit']
        for source,accepted in (('',False),('d240f16bc',False),('A'*40,False),('a'*39,False),
            ('a'*41,False),('refs/heads/main',False),('a'*40+'\n',False),
            ('$(echo unsafe)',False),('d240f16bc9c8838d38f803b8b07fdb488fa0de89',True)):
            result=subprocess.run(['bash','-euc',script],env={**os.environ,'SOURCE_COMMIT':source},capture_output=True,text=True)
            with self.subTest(source=source):self.assertEqual(result.returncode==0,accepted,result.stderr)

    def test_sight_orthogonal_checkout_and_ancestry_fail_before_business(self):
        import os
        script=self.orthogonal_source_steps()['Verify orthogonal sight source ancestry']
        with tempfile.TemporaryDirectory()as directory:
            repo=Path(directory)
            def git(*args):return subprocess.check_output(['git',*args],cwd=repo,stderr=subprocess.DEVNULL).decode().strip()
            git('init','--initial-branch=main');git('config','user.name','source-contract');git('config','user.email','source-contract@example.invalid')
            git('commit','--allow-empty','-m','source');source=git('rev-parse','HEAD')
            git('commit','--allow-empty','-m','dispatch');dispatch=git('rev-parse','HEAD')
            tree=git('rev-parse','HEAD^{tree}');foreign=git('commit-tree',tree,'-m','unrelated source')
            for selected,head,planned,accepted in ((source,source,dispatch,True),(dispatch,source,dispatch,False),
                (foreign,foreign,dispatch,False),(source,source,foreign,False)):
                git('checkout','--detach',head)
                result=subprocess.run(['bash','-euc',script],cwd=repo,env={**os.environ,'SOURCE_COMMIT':selected,'DISPATCH_COMMIT':planned},capture_output=True,text=True)
                with self.subTest(selected=selected,head=head,dispatch=planned):
                    self.assertEqual(result.returncode==0,accepted,result.stderr)
                    if accepted:self.assertIn(f'source commit={selected}; dispatch commit={planned}',result.stdout)

    def test_sight_orthogonal_requires_manual_fixed_mixed_matrix(self):
        source=SCRIPT.parents[2]
        paths=('Makefile','.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py',
            'scripts/test/online-hosted-raster-sight-orthogonal-gate.sh',
            'business/scripts/online-raster-sight-orthogonal-fixture.py',
            'scripts/test/raster-sight-orthogonal-persistence-online.py',
            'scripts/test/raster-viewshed-persistence-online.py',
            'scripts/utils/online_raster_lineage.py',
            'engines/geopython-workflow/test_online_sight_orthogonal_fixture.py',
            'system/backend/cmd/online-test-fixture/main.go','system/backend/cmd/online-test-fixture/main_test.go')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-sight-orthogonal-persistence'}
        CHECK.validate_raster_sight_orthogonal(self.repository,registered)
        for relative,fragment in ((paths[0],'test_online_sight_orthogonal_fixture.py'),
            (paths[1],"inputs.suite != 'raster-sight-orthogonal-persistence'"),
            (paths[1],'      sight_orthogonal_source_commit:\n'),
            (paths[1],'[[ "$SOURCE_COMMIT" =~ ^[0-9a-f]{40}$ ]]'),
            (paths[1],'ref: ${{ inputs.sight_orthogonal_source_commit }}'),
            (paths[1],'[ "$(git rev-parse HEAD)" = "$SOURCE_COMMIT" ]'),
            (paths[1],'git merge-base --is-ancestor "$SOURCE_COMMIT" "$DISPATCH_COMMIT"'),
            (paths[1],"printf 'Orthogonal sight source commit=%s; dispatch commit=%s"),
            (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),
            (paths[3],'--suite raster-sight-orthogonal-persistence'),
            (paths[5],'scan_preparation=True'),(paths[6],'source_grant_participants'),
            (paths[5],'source_scan_client = view.source_scan_client'),(paths[5],'check_scan_inventory = view.check_scan_inventory'),
            (paths[6],'def source_scan_client'),(paths[6],'def check_scan_inventory'),
            (paths[4],"'north.csv':('north.tif','sight'),"),
            (paths[5],'COUNTS=(16,40,776,57)'),(paths[5],'raster.strict_sizes'),
            (paths[6],'profile.validate_persisted'),(paths[6],'lineage.verify_archive'),
            (paths[7],"'raster-sight-orthogonal-persistence': 'sight-orthogonal-lineage'"),
            (paths[8],'checks==776'),
            (paths[9],'case \"raster-slope-orthogonal-persistence\", \"raster-sight-orthogonal-persistence\", \"sql-pool-consumer-flow\", \"transfer-continuous-events\", \"metric-service-revision-lifecycle\":'),
            (paths[10],'TestSightOrthogonalPreparationKeepsConsumerTwelveAndSeparateThirteen')):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original)
            target.write_text(original.replace(fragment,''if relative==paths[4]else'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_sight_orthogonal(self.repository,registered)
            target.write_text(original)

    def test_viewshed_requires_manual_nfs_and_fixed_matrix(self):
        source = SCRIPT.parents[2]
        paths = ('Makefile', '.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py',
                 'scripts/test/online-hosted-raster-viewshed-gate.sh',
                 'business/scripts/online-raster-viewshed-fixture.py',
                 'scripts/test/raster-viewshed-persistence-online.py',
                 'scripts/test/raster-viewshed-persistence-online_test.py',
                 'scripts/utils/online_raster_lineage.py',
                 'engines/geopython-workflow/test_online_viewshed_fixture.py',
                 'system/backend/cmd/online-test-fixture/main_test.go')
        for relative in paths:
            target = self.repository/relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source/relative, target)
        registered = {'raster-viewshed-persistence'}
        CHECK.validate_raster_viewshed(self.repository, registered)
        changes = ((paths[0], 'test_online_viewshed_fixture.py'),
                   (paths[1], "inputs.suite != 'raster-viewshed-persistence'"),
                   (paths[3], 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),
                   (paths[4], "'flat.cog.tif':('flat.tif','direct'),"),
                   (paths[5], '(16, 36, 712, 53)'),
                   (paths[5], 'lineage.verify_archive'),
                   (paths[5], 'raster.strict_sizes'),
                   (paths[5], 'metadata_factory=PreparedViewshedMetadata'),
                   (paths[7], "'raster-viewshed-persistence': 'viewshed-lineage'"),
                   (paths[8], 'test_viewshed_real_exact_failure_node_language_and_zero_publication'))
        for relative, fragment in changes:
            target = self.repository/relative
            original = target.read_text()
            self.assertIn(fragment, original)
            target.write_text(original.replace(fragment, '' if relative == paths[4] else 'omitted'))
            with self.subTest(relative=relative, fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_viewshed(self.repository, registered)
            target.write_text(original)

    def test_line_of_sight_requires_manual_nfs_and_fixed_matrix(self):
        source = SCRIPT.parents[2]
        paths = ('Makefile', '.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py',
                 'scripts/test/online-hosted-raster-line-of-sight-gate.sh',
                 'business/scripts/online-raster-line-of-sight-fixture.py',
                 'scripts/test/raster-line-of-sight-persistence-online.py',
                 'scripts/test/raster-line-of-sight-persistence-online_test.py',
                 'scripts/utils/online_raster_lineage.py',
                 'engines/geopython-workflow/test_online_line_of_sight_fixture.py')
        for relative in paths:
            target = self.repository/relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source/relative, target)
        registered = {'raster-line-of-sight-persistence'}
        CHECK.validate_raster_line_of_sight(self.repository, registered)
        changes = ((paths[0], 'test_online_line_of_sight_fixture.py'),
                   (paths[1], "inputs.suite != 'raster-line-of-sight-persistence'"),
                   (paths[3], 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),
                   (paths[4], "'flat.csv': 'visible',"),
                   (paths[5], '(16, 36, 712, 53)'),
                   (paths[5], 'lineage.verify_archive'),
                   (paths[5], 'immutable(archive/name, payload)'),
                   (paths[7], "'raster-line-of-sight-persistence': 'line-of-sight-lineage'"),
                   (paths[8], 'test_line_of_sight_real_exact_failure_node_language_and_no_publication'))
        for relative, fragment in changes:
            target = self.repository/relative
            original = target.read_text()
            self.assertIn(fragment, original)
            target.write_text(original.replace(fragment, '' if relative == paths[4] else 'omitted'))
            with self.subTest(relative=relative, fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_line_of_sight(self.repository, registered)
            target.write_text(original)

    def test_profile_curvature_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        required={
            '.github/workflows/online-t4-gates.yml':("inputs.suite != 'raster-profile-curvature-persistence'","if: github.event_name == 'workflow_dispatch' && inputs.suite == 'raster-profile-curvature-persistence'"),
            'scripts/test/online-hosted-raster-profile-curvature-gate.sh':('ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600','--suite raster-workflow','--mount','online-raster-profile-curvature-fixture.py stop'),
            'scripts/test/raster-profile-curvature-persistence-online.py':('raster.strict_sizes','raster.EDITOR_PERMISSIONS','case_inputs(name)','SubmittedLanguageClient','overview_count','query language rewrote stored failure','curvature_method','flat_zero_verified','zero_gradient_nodata_verified','mean_control_verified','mean_controls_equal'),
            'business/scripts/online-raster-profile-curvature-fixture.py':('np.linalg.lstsq','np.linalg.solve','GDAL_TIFF_INTERNAL_MASK','small.cog.tif','1/metre','source file changed','full_check=True','semantic_masks','math.fsum','np.einsum','mean-default.cog.tif','mean-explicit.cog.tif','stationary.cog.tif','flat.cog.tif'),
            'engines/geopython-workflow/test_online_profile_curvature_fixture.py':('test_profile_curvature_persistence_real_gdal_twelve_cog_chains_and_complete_pixels','test_profile_curvature_persistence_twenty_six_failures_no_publication','forced_centre'),
            'Makefile':('test_online_profile_curvature_fixture.py','test-raster-profile-curvature-online-runner','scripts/test/raster-profile-curvature-persistence-online_test.py','test_profile_curvature_requires_manual_nfs_full_pixels_and_regressions')}
        for relative in ('scripts/test/online-gate.py',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_profile_curvature(self.repository,{'raster-profile-curvature-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_profile_curvature(self.repository,{'raster-profile-curvature-persistence'})
                target.write_text(original)

    def test_tangential_curvature_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        required={
            '.github/workflows/online-t4-gates.yml':("inputs.suite != 'raster-tangential-curvature-persistence'","if: github.event_name == 'workflow_dispatch' && inputs.suite == 'raster-tangential-curvature-persistence'"),
            'scripts/test/online-hosted-raster-tangential-curvature-gate.sh':('ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600','--suite raster-workflow','--mount','online-raster-tangential-curvature-fixture.py stop'),
            'scripts/test/raster-tangential-curvature-persistence-online.py':('raster.strict_sizes','raster.EDITOR_PERMISSIONS','case_inputs(name)','SubmittedLanguageClient','overview_count','query language rewrote stored failure','curvature_method','flat_zero_verified','zero_gradient_nodata_verified','mean_control_verified','mean_controls_equal','directional_identity_verified','directional_identity_pixels','profile_control_verified','tiny_gradient_verified','plan_distinction_verified'),
            'business/scripts/online-raster-tangential-curvature-fixture.py':('np.linalg.lstsq','np.linalg.solve','GDAL_TIFF_INTERNAL_MASK','small.cog.tif','1/metre','source file changed','full_check=True','semantic_masks','math.fsum','np.einsum','mean-default.cog.tif','mean-explicit.cog.tif','stationary.cog.tif','flat.cog.tif','profile-control.cog.tif','mode_controls','saved directional curvatures do not sum to twice the mean'),
            'engines/geopython-workflow/test_online_tangential_curvature_fixture.py':('test_tangential_curvature_persistence_real_gdal_thirteen_cog_chains_and_complete_pixels','test_tangential_curvature_persistence_twenty_six_failures_no_publication','forced_centre'),
            'Makefile':('test_online_tangential_curvature_fixture.py','test-raster-tangential-curvature-online-runner','scripts/test/raster-tangential-curvature-persistence-online_test.py','test_tangential_curvature_requires_manual_nfs_full_pixels_and_regressions')}
        for relative in ('scripts/test/online-gate.py',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_tangential_curvature(self.repository,{'raster-tangential-curvature-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_tangential_curvature(self.repository,{'raster-tangential-curvature-persistence'})
                target.write_text(original)

    def test_approved_raster_suites_require_bounded_internal_lineage_observer(self):
        source=SCRIPT.parents[2]
        paths=['scripts/utils/online_raster_lineage.py','scripts/test/online-raster-lineage_test.py','Makefile',
               'scripts/test/online-hosted-raster-cut-fill-gate.sh','scripts/test/online-hosted-raster-tpi-gate.sh','scripts/test/online-hosted-raster-tri-gate.sh','scripts/test/online-hosted-raster-roughness-gate.sh','scripts/test/online-hosted-raster-surface-area-gate.sh','scripts/test/online-hosted-raster-twi-gate.sh', 'scripts/test/online-hosted-raster-spi-gate.sh', 'scripts/test/online-hosted-raster-sieve-gate.sh', 'scripts/test/online-hosted-raster-focal-percentile-gate.sh']
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_lineage_observer(self.repository,{'raster-tpi-persistence'})
        mutations=[(paths[0],'BEGIN READ ONLY;'),(paths[0],'actor_principal_id'),(paths[0],'workflow_matches'),
                   (paths[0],'closed(internal, expected)'),(paths[1],'test_public_cannot_expose_operations_or_omit_them'),
                   (paths[3],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[4],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[5],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[6],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[7],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[8],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[9],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[10],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   (paths[11],'run_logged python3 scripts/utils/online_raster_lineage.py prepare'),
                   ('Makefile','scripts/test/online-raster-lineage_test.py')]
        for relative,fragment in self.contract_mutations(mutations):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_lineage_observer(self.repository,{'raster-tpi-persistence'})
            target.write_text(original)

    def test_tpi_requires_manual_nfs_exact_pixels_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-tpi-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-workflow', '--wait-protection-owners develop,manager', 'online-raster-tpi-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'), 'scripts/test/raster-tpi-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'raster.strict_sizes', 'raster.validate_target_item', 'raster.wait_lineage', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_tpi', 'unit_unknown', 'validate_lineage', 'input.source', 'output.save', 'archived_cogs', 'incomplete fixed TPI matrix', 'oracle_prepare', 'oracle_cleanup', 'all 429 full target checks are required', 'physical_verification_calls', 'substage_ms', 'physical_profile_ms', 'ADDP_ONLINE_TPI_ORACLE_ANCHOR_SHA256'), 'business/scripts/online-raster-tpi-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'expected_dem', 'context.prec=2500', 'Decimal(8)', 'np.unique', 'np.array_equal(actual,expected,equal_nan=True)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'nearest_overviews', 'metre', 'int64.cog.tif', 'uint64.cog.tif', 'saddle.cog.tif', 'sparse.cog.tif', 'archive_cogs', 'tpi-cogs-manifest.json', 'previous archived COG changed', 'previous COG manifest inventory differs', 'archived COG byte identity differs', 'def prepare_oracle', 'def load_expected', 'def cleanup_oracle', 'oracle anchor is required', 'oracle cache hash changed', 'allow_pickle=False', 'source_hash_ms', 'cache_load_ms', 'worker_transport_ms'), 'engines/geopython-workflow/test_online_tpi_fixture.py': ('test_tpi_persistence_real_gdal_thirteen_chains_complete_exact_pixels_and_original_cogs', 'test_tpi_persistence_twenty_six_accurate_bilingual_failures_no_publication', 'test_tpi_persistence_oracle_rejects_physical_corruption', 'one_ulp', 'centre_in_mean', 'test_tpi_original_cog_archive_cannot_change_or_silently_repair', 'test_tpi_worker_stdin_is_repository_independent_and_sources_remain_immutable', 'test_tpi_cached_expectation_never_caches_actual_pixels_or_rebuilds_on_hit', 'test_tpi_oracle_cache_poison_or_cross_scope_fails', 'test_tpi_partial_oracle_preparation_always_has_an_owned_cleanup'), 'Makefile': ('test-raster-tpi-online-runner', 'test_online_tpi_fixture.py', 'scripts/test/raster-tpi-persistence-online_test.py', 'scripts/test/online-raster-tpi-fixture_test.py', 'scripts/test/online-hosted-raster-tpi-gate_test.py', 'test_tpi_requires_manual_nfs_exact_pixels_archive_and_regressions'), 'scripts/test/online-raster-tpi-fixture_test.py': ('test_private_anchor_rejects_omission_tampering_and_cross_run_before_runtime', 'test_partial_host_preparation_cleanup_is_mandatory_and_bound'), 'scripts/test/raster-tpi-persistence-online_test.py': ('test_oracle_preparation_and_cleanup_are_inside_progress_and_all_429_checks_remain', 'test_oracle_failures_cleanup_and_preserve_first_failure', 'test_cache_and_timing_proofs_cannot_be_omitted_or_rebound')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_tpi(self.repository,{'raster-tpi-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_tpi(self.repository,{'raster-tpi-persistence'})
                target.write_text(original)
        for relative,key,original_fragment in [('business/scripts/online-raster-tpi-fixture.py','CASES',"'flat.cog.tif':('flat.tif',2,'metre','direct'),"),('scripts/test/raster-tpi-persistence-online.py','FAILURES',"'offset',")]:
            target=self.repository/relative;original=target.read_text();self.assertIn(original_fragment,original);target.write_text(original.replace(original_fragment,'',1))
            with self.subTest(key=key),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_tpi(self.repository,{'raster-tpi-persistence'})
            target.write_text(original)

    def test_tri_requires_manual_nfs_exact_pixels_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-tri-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-workflow', '--wait-protection-owners develop,manager', 'online-raster-tri-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'), 'scripts/test/raster-tri-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'raster.strict_sizes', 'raster.validate_target_item', 'raster.wait_lineage', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_tri', 'unit_unknown', 'validate_lineage', 'input.source', 'output.save', 'archived_cogs', 'incomplete fixed TRI matrix', 'oracle_prepare', 'oracle_cleanup', 'all 429 full target checks are required', 'physical_verification_calls', 'substage_ms', 'physical_profile_ms', 'ADDP_ONLINE_TRI_ORACLE_ANCHOR_SHA256', 'nonnegative_verified', 'inclined plane or saddle must have strictly positive complete TRI values'), 'business/scripts/online-raster-tri-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'expected_dem', 'context.prec=2500', 'sum((centre-v)**2 for v in samples).sqrt()*factor', 'np.unique', 'np.array_equal(actual,expected,equal_nan=True)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'nearest_overviews', 'metre', 'int64.cog.tif', 'uint64.cog.tif', 'saddle.cog.tif', 'sparse.cog.tif', 'archive_cogs', 'tri-cogs-manifest.json', 'previous archived COG changed', 'previous COG manifest inventory differs', 'archived COG byte identity differs', 'def prepare_oracle', 'def load_expected', 'def cleanup_oracle', 'oracle anchor is required', 'oracle cache hash changed', 'allow_pickle=False', 'source_hash_ms', 'cache_load_ms', 'worker_transport_ms', 'negative Riley TRI value', 'inclined plane or saddle TRI must be positive', 'nonnegative_verified'), 'engines/geopython-workflow/test_online_tri_fixture.py': ('test_tri_persistence_real_gdal_thirteen_chains_complete_exact_pixels_and_original_cogs', 'test_tri_persistence_twenty_six_accurate_bilingual_failures_no_publication', 'test_tri_persistence_oracle_rejects_physical_corruption', 'one_ulp', 'rms', 'test_tri_original_cog_archive_cannot_change_or_silently_repair', 'test_tri_worker_stdin_is_repository_independent_and_sources_remain_immutable', 'test_tri_cached_expectation_never_caches_actual_pixels_or_rebuilds_on_hit', 'test_tri_oracle_cache_poison_or_cross_scope_fails', 'test_tri_partial_oracle_preparation_always_has_an_owned_cleanup'), 'Makefile': ('test-raster-tri-online-runner', 'test_online_tri_fixture.py', 'scripts/test/raster-tri-persistence-online_test.py', 'scripts/test/online-raster-tri-fixture_test.py', 'scripts/test/online-hosted-raster-tri-gate_test.py', 'test_tri_requires_manual_nfs_exact_pixels_archive_and_regressions'), 'scripts/test/online-raster-tri-fixture_test.py': ('test_private_anchor_rejects_omission_tampering_and_cross_run_before_runtime', 'test_partial_host_preparation_cleanup_is_mandatory_and_bound'), 'scripts/test/raster-tri-persistence-online_test.py': ('test_oracle_preparation_and_cleanup_are_inside_progress_and_all_429_checks_remain', 'test_oracle_failures_cleanup_and_preserve_first_failure', 'test_cache_and_timing_proofs_cannot_be_omitted_or_rebound')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_tri(self.repository,{'raster-tri-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_tri(self.repository,{'raster-tri-persistence'})
                target.write_text(original)
        for relative,key,original_fragment in [('business/scripts/online-raster-tri-fixture.py','CASES',"'flat.cog.tif':('flat.tif',2,'metre','direct'),"),('scripts/test/raster-tri-persistence-online.py','FAILURES',"'offset',")]:
            target=self.repository/relative;original=target.read_text();self.assertIn(original_fragment,original);target.write_text(original.replace(original_fragment,'',1))
            with self.subTest(key=key),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_tri(self.repository,{'raster-tri-persistence'})
            target.write_text(original)


    def test_roughness_requires_manual_nfs_exact_pixels_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-roughness-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-workflow', '--wait-protection-owners develop,manager', 'online-raster-roughness-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'), 'scripts/test/raster-roughness-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'raster.strict_sizes', 'raster.validate_target_item', 'raster.wait_lineage', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_roughness', 'unit_unknown', 'validate_lineage', 'input.source', 'output.save', 'archived_cogs', 'incomplete fixed ROUGHNESS matrix', 'oracle_prepare', 'oracle_cleanup', 'all 429 full target checks are required', 'physical_verification_calls', 'substage_ms', 'physical_profile_ms', 'ADDP_ONLINE_ROUGHNESS_ORACLE_ANCHOR_SHA256', 'nonnegative_verified', 'inclined plane or saddle must have strictly positive complete ROUGHNESS values'), 'business/scripts/online-raster-roughness-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'expected_dem', 'context.prec=2500', '(max(samples)-min(samples))*factor', 'np.unique', 'np.array_equal(actual,expected,equal_nan=True)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'nearest_overviews', 'metre', 'int64.cog.tif', 'uint64.cog.tif', 'saddle.cog.tif', 'sparse.cog.tif', 'archive_cogs', 'roughness-cogs-manifest.json', 'previous archived COG changed', 'previous COG manifest inventory differs', 'archived COG byte identity differs', 'def prepare_oracle', 'def load_expected', 'def cleanup_oracle', 'oracle anchor is required', 'oracle cache hash changed', 'allow_pickle=False', 'source_hash_ms', 'cache_load_ms', 'worker_transport_ms', 'negative nine-point roughness value', 'inclined plane or saddle ROUGHNESS must be positive', 'nonnegative_verified', 'centre extrema or opposite-neighbour full range differs', 'inclined plane full range must be ten metres'), 'engines/geopython-workflow/test_online_roughness_fixture.py': ('test_roughness_persistence_real_gdal_thirteen_chains_complete_exact_pixels_and_original_cogs', 'test_roughness_persistence_twenty_six_accurate_bilingual_failures_no_publication', 'test_roughness_persistence_oracle_rejects_physical_corruption', 'one_ulp', 'half_range', 'test_roughness_original_cog_archive_cannot_change_or_silently_repair', 'test_roughness_worker_stdin_is_repository_independent_and_sources_remain_immutable', 'test_roughness_cached_expectation_never_caches_actual_pixels_or_rebuilds_on_hit', 'test_roughness_oracle_cache_poison_or_cross_scope_fails', 'test_roughness_partial_oracle_preparation_always_has_an_owned_cleanup', 'test_roughness_independent_oracle_rejects_centre_omission_and_detrending', 'exclude_centre_max', 'exclude_centre_min', 'max_centre_difference', 'detrend_plane'), 'Makefile': ('test-raster-roughness-online-runner', 'test_online_roughness_fixture.py', 'scripts/test/raster-roughness-persistence-online_test.py', 'scripts/test/online-raster-roughness-fixture_test.py', 'scripts/test/online-hosted-raster-roughness-gate_test.py', 'test_roughness_requires_manual_nfs_exact_pixels_archive_and_regressions'), 'scripts/test/online-raster-roughness-fixture_test.py': ('test_private_anchor_rejects_omission_tampering_and_cross_run_before_runtime', 'test_partial_host_preparation_cleanup_is_mandatory_and_bound'), 'scripts/test/raster-roughness-persistence-online_test.py': ('test_oracle_preparation_and_cleanup_are_inside_progress_and_all_429_checks_remain', 'test_oracle_failures_cleanup_and_preserve_first_failure', 'test_cache_and_timing_proofs_cannot_be_omitted_or_rebound')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_roughness(self.repository,{'raster-roughness-persistence','raster-surface-area-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_roughness(self.repository,{'raster-roughness-persistence','raster-surface-area-persistence'})
                target.write_text(original)
        for relative,key,original_fragment in [('business/scripts/online-raster-roughness-fixture.py','CASES',"'flat.cog.tif':('flat.tif',2,'metre','direct'),"),('scripts/test/raster-roughness-persistence-online.py','FAILURES',"'offset',")]:
            target=self.repository/relative;original=target.read_text();self.assertIn(original_fragment,original);target.write_text(original.replace(original_fragment,'',1))
            with self.subTest(key=key),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_roughness(self.repository,{'raster-roughness-persistence','raster-surface-area-persistence'})
            target.write_text(original)


    def test_twi_requires_manual_nfs_full_oracle_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-twi-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-workflow', '--wait-protection-owners develop,manager', 'online-raster-twi-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600', 'online_raster_lineage.py prepare'), 'scripts/test/raster-twi-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'raster.strict_sizes', 'raster.validate_target_item', 'raster.wait_lineage', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_twi', 'input.area', 'input.slope', 'input.source', 'output.save', 'source_bindings', 'archived_cogs', 'incomplete fixed TWI matrix', 'oracle_prepare', 'oracle_cleanup', 'all 66 calls and 833 full target checks are required', 'physical_verification_calls', 'full_target_checks', 'ADDP_ONLINE_TWI_ORACLE_ANCHOR_SHA256', 'query language rewrote stored failure', 'fixed_area_over_width_verified', 'no_slope_threshold_verified',"maximum=52 if name=='negative'",'len(self.stages)>=113'), 'business/scripts/online-raster-twi-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'expected_inputs', 'context.prec=200', 'for odd in range(599,0,-2)', 'denominator=Decimal(odd)-x*x/denominator', '(Decimal(a)/d/tangents[b]).ln()', 'measurement_width', 'np.array_equal(actual,expected,equal_nan=True)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'nearest_overviews', 'int64.cog.tif', 'uint64.cog.tif', 'disjoint.cog.tif', 'zero-slope.cog.tif', 'archive_cogs', 'twi-cogs-manifest.json', 'previous archived COG changed', 'previous COG manifest inventory differs', 'archived COG byte identity differs', 'def prepare_oracle', 'def load_expected', 'def cleanup_oracle', 'oracle anchor is required', 'oracle cache hash changed', 'allow_pickle=False', 'joint_coverage_verified', 'dimensionless_unit_verified', 'fixed_area_over_width_verified', 'no_slope_threshold_verified', 'legal_signed_zero_verified'), 'engines/geopython-workflow/test_online_twi_fixture.py': ('test_twi_persistence_real_gdal_fourteen_chains_exact_pixels_mask_and_original_cogs', 'test_twi_persistence_fifty_two_accurate_bilingual_failures_no_publication', 'test_twi_persistence_oracle_rejects_physical_corruption', 'one_ulp', 'test_twi_independent_oracle_rejects_wrong_semantics', 'width_multiplied', 'count_as_area', 'base10', 'tiny_threshold', 'test_twi_original_cog_archive_cannot_change_or_silently_repair', 'test_twi_worker_stdin_is_repository_independent_and_sources_remain_immutable', 'test_twi_cached_expectation_never_caches_actual_pixels_or_rebuilds_on_hit', 'test_twi_oracle_cache_poison_or_cross_scope_fails', 'test_twi_partial_oracle_preparation_always_has_an_owned_cleanup'), 'Makefile': ('test-raster-twi-online-runner', 'test_online_twi_fixture.py', 'scripts/test/raster-twi-persistence-online_test.py', 'scripts/test/online-raster-twi-fixture_test.py', 'scripts/test/online-hosted-raster-twi-gate_test.py', 'test_twi_requires_manual_nfs_full_oracle_archive_and_regressions'), 'scripts/test/online-raster-twi-fixture_test.py': ('test_private_anchor_rejects_omission_tampering_and_cross_run_before_runtime', 'test_partial_host_preparation_cleanup_is_mandatory_and_bound'), 'scripts/test/raster-twi-persistence-online_test.py': ('test_complete_14_success_52_bilingual_failures_833_full_checks_and_archive', 'test_role_bound_lineage_rejects_swaps_missing_extra_duplicates_and_operations', 'test_signed_counts_empty_results_flags_and_original_cog_receipts_are_mandatory', 'test_oracle_failures_cleanup_and_preserve_first_failure', 'test_cache_and_timing_proofs_cannot_be_omitted_or_rebound')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_twi(self.repository,{'raster-twi-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_twi(self.repository,{'raster-twi-persistence'})
                target.write_text(original)
        for relative,fragment in self.contract_mutations([('business/scripts/online-raster-twi-fixture.py',"'degree.cog.tif':"),('scripts/test/raster-twi-persistence-online.py',"'slope_offset'")]):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original);target.write_text(original.replace(fragment,"'removed.cog.tif':"if fragment.endswith(':')else"'removed'",1))
            with self.subTest(matrix=relative),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_twi(self.repository,{'raster-twi-persistence'})
            target.write_text(original)
        target=self.repository/'business/scripts/online-raster-twi-fixture.py';original=target.read_text()
        old="'degree.cog.tif':('area.tif','slope-degree.tif','degree','direct')"
        self.assertIn(old,original);target.write_text(original.replace(old,old.replace("'degree','direct'","'percent','direct'"),1))
        with self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_twi(self.repository,{'raster-twi-persistence'})
        target.write_text(original)


    def test_focal_percentile_requires_manual_nfs_full_oracle_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-focal-percentile-gate.sh': ('start_online_geopython_runtime', '--mount', '--suite raster-focal-percentile-persistence', '--wait-protection-owners develop,manager', 'online-raster-focal-percentile-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600', 'online_raster_lineage.py prepare'), 'scripts/test/raster-focal-percentile-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'raster.strict_sizes', 'validate_target_item(item,expectation', 'view.collect_public_lineage', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_focal_statistics', 'input.source', 'output.save', 'source_bindings', 'archived_cogs', 'incomplete fixed PERCENTILE matrix', 'oracle_prepare', 'oracle_cleanup', 'all 52 calls and 712 full target checks are required', 'ADDP_ONLINE_FOCAL_PERCENTILE_ORACLE_ANCHOR_SHA256', 'query language rewrote stored failure', "maximum=36 if name=='negative'", 'len(self.stages)>=105', 'Meta fabricated missing spatial facts', 'actual endpoint/median comparison evidence differs'), 'business/scripts/online-raster-focal-percentile-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'expected_inputs', 'from fractions import Fraction', 'position=(len(ordered)-1)*Fraction(float(percentile))/100', 'scalar_value(sample,percentile)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'nearest_overviews', 'archive_cogs', 'percentile-cogs-manifest.json', 'previous archived COG changed', 'previous COG manifest inventory differs', 'archived COG byte identity differs', 'def prepare_oracle', 'def load_expected', 'def cleanup_oracle', 'oracle anchor is required', 'oracle cache hash changed', 'allow_pickle=False', 'independent_fraction_oracle_verified', 'linear_position_verified', 'explicit_selected_band_verified', 'percentile_encoding_verified', 'missing source CRS was fabricated', 'actual percentile endpoint or median control differs', 'RTOL=4e-15', 'ATOL=0.'), 'engines/geopython-workflow/test_online_focal_percentile_fixture.py': ('test_percentile_persistence_real_gdal_sixteen_chains_complete_controls_pixels_masks_and_cogs', 'test_percentile_persistence_thirty_six_accurate_submitted_language_failures_no_publication', 'test_percentile_complex_alpha_is_separate_native_mixed_mem_evidence_only', 'test_percentile_persistence_oracle_rejects_physical_corruption', 'one_ulp', 'test_percentile_oracle_rejects_wrong_rank_precision_scale_and_coverage', 'nearest_rank', 'median_instead', 'implicit_scale', 'zero_discarded', 'hole_filled', 'test_percentile_original_cog_archive_cannot_change_or_silently_repair', 'test_percentile_worker_stdin_is_repository_independent_and_sources_remain_immutable', 'test_percentile_cached_expectation_never_caches_actual_pixels_or_rebuilds_on_hit', 'test_percentile_oracle_cache_poison_or_cross_scope_fails', 'test_percentile_partial_oracle_preparation_always_has_an_owned_cleanup'), 'Makefile': ('test-raster-focal-percentile-online-runner', 'test_online_focal_percentile_fixture.py', 'scripts/test/raster-focal-percentile-persistence-online_test.py', 'scripts/test/online-raster-focal-percentile-fixture_test.py', 'scripts/test/online-hosted-raster-focal-percentile-gate_test.py', 'test_focal_percentile_requires_manual_nfs_full_oracle_archive_and_regressions'), 'scripts/test/online-raster-focal-percentile-fixture_test.py': ('test_private_anchor_rejects_omission_tampering_and_cross_run_before_runtime', 'test_partial_host_preparation_cleanup_is_mandatory_and_bound'), 'scripts/test/raster-focal-percentile-persistence-online_test.py': ('test_complete_16_success_36_submitted_language_failures_712_full_checks_and_archive', 'test_role_bound_lineage_rejects_swaps_missing_extra_duplicates_and_operations', 'test_signed_counts_empty_results_flags_and_original_cog_receipts_are_mandatory', 'test_oracle_failures_cleanup_and_preserve_first_failure', 'test_cache_and_timing_proofs_cannot_be_omitted_or_rebound', 'test_unlocated_artifact_and_meta_reject_fabricated_location')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_percentile(self.repository,{'raster-focal-percentile-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_percentile(self.repository,{'raster-focal-percentile-persistence'})
                target.write_text(original)
        for relative,fragment in self.contract_mutations([('business/scripts/online-raster-focal-percentile-fixture.py',"'p33-5.cog.tif':"),
                                  ('scripts/test/raster-focal-percentile-persistence-online.py',"'band_zero'")]):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,"'removed'",1))
            with self.assertRaises((CHECK.RegistrationError,SyntaxError)):CHECK.validate_raster_focal_percentile(self.repository,{'raster-focal-percentile-persistence'})
            target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-percentile-fixture.py';original=target.read_text()
        target.write_text(original.replace("'percentile',33.3,'direct'","'percentile',33.4,'direct'",1))
        with self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_focal_percentile(self.repository,{'raster-focal-percentile-persistence'})
        target.write_text(original)

    def test_sieve_requires_manual_nfs_full_oracle_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-sieve-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-sieve-persistence', '--wait-protection-owners develop,manager', 'online-raster-sieve-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600', 'online_raster_lineage.py prepare'), 'scripts/test/raster-sieve-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'raster.strict_sizes', 'validate_target_item(item,expectation', 'raster.wait_lineage', 'view.check_scan_inventory', 'view.source_scan_client', 'base.reject_workflow_parameter', 'metadata.cleanup()', 'inventory_reader(env,tenant,known_executions)', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_sieve', 'input.source', 'output.save', 'source_bindings', 'archived_cogs', 'incomplete fixed SIEVE matrix', 'oracle_prepare', 'oracle_cleanup', 'all 34 calls and 189 full target checks are required', 'physical_verification_calls', 'full_target_checks', 'ADDP_ONLINE_SIEVE_ORACLE_ANCHOR_SHA256', 'query language rewrote stored failure', "maximum=28 if name=='negative'", 'len(self.stages)>=57', 'Meta fabricated missing spatial facts'), 'business/scripts/online-raster-sieve-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'expected_inputs', 'from collections import deque', 'len(pixels)<minimum', 'len(components[other][1])>=minimum', 'donor_ids=set()', 'np.array_equal(actual,expected,equal_nan=True)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'nearest_overviews', 'archive_cogs', 'sieve-cogs-manifest.json', 'previous archived COG changed', 'previous COG manifest inventory differs', 'archived COG byte identity differs', 'def prepare_oracle', 'def load_expected', 'def cleanup_oracle', 'oracle anchor is required', 'oracle cache hash changed', 'allow_pickle=False', 'independent_bfs_oracle_verified', 'frozen_components_verified', 'explicit_connectivity_verified', 'classification_encoding_verified', 'missing source CRS was fabricated'), 'engines/geopython-workflow/test_online_sieve_fixture.py': ('test_sieve_persistence_real_gdal_six_chains_exact_pixels_mask_and_original_cogs', 'test_sieve_persistence_twenty_eight_accurate_bilingual_failures_no_publication', 'test_sieve_persistence_oracle_rejects_physical_corruption', 'one_ulp', 'test_sieve_independent_oracle_rejects_wrong_semantics', 'wrong_connectivity', 'threshold_inclusive', 'class_global_count', 'small_transit', 'iterated_growth', 'nodata_fill', 'no_donor_replaced', 'implicit_scale', 'zero_discarded', 'test_sieve_original_cog_archive_cannot_change_or_silently_repair', 'test_sieve_worker_stdin_is_repository_independent_and_sources_remain_immutable', 'test_sieve_cached_expectation_never_caches_actual_pixels_or_rebuilds_on_hit', 'test_sieve_oracle_cache_poison_or_cross_scope_fails', 'test_sieve_partial_oracle_preparation_always_has_an_owned_cleanup'), 'Makefile': ('test-raster-sieve-online-runner', 'test_online_sieve_fixture.py', 'scripts/test/raster-sieve-persistence-online_test.py', 'scripts/test/online-raster-sieve-fixture_test.py', 'scripts/test/online-hosted-raster-sieve-gate_test.py', 'test_sieve_requires_manual_nfs_full_oracle_archive_and_regressions'), 'scripts/test/online-raster-sieve-fixture_test.py': ('test_private_anchor_rejects_omission_tampering_and_cross_run_before_runtime', 'test_partial_host_preparation_cleanup_is_mandatory_and_bound'), 'scripts/test/raster-sieve-persistence-online_test.py': ('test_complete_6_success_28_bilingual_failures_189_full_checks_and_archive', 'test_role_bound_lineage_rejects_swaps_missing_extra_duplicates_and_operations', 'test_signed_counts_empty_results_flags_and_original_cog_receipts_are_mandatory', 'test_oracle_failures_cleanup_and_preserve_first_failure', 'test_cache_and_timing_proofs_cannot_be_omitted_or_rebound', 'test_unlocated_artifact_and_meta_reject_fabricated_location')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_sieve(self.repository,{'raster-sieve-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_sieve(self.repository,{'raster-sieve-persistence'})
                target.write_text(original)
        for relative,fragment in self.contract_mutations([('business/scripts/online-raster-sieve-fixture.py',"'four.cog.tif':"),('scripts/test/raster-sieve-persistence-online.py',"'threshold_boolean'")]):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original);target.write_text(original.replace(fragment,"'removed.cog.tif':"if fragment.endswith(':')else"'removed'",1))
            with self.subTest(matrix=relative),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_sieve(self.repository,{'raster-sieve-persistence'})
            target.write_text(original)
        target=self.repository/'business/scripts/online-raster-sieve-fixture.py';original=target.read_text()
        old="'four.cog.tif':('classes.tif',5,4,'direct')"
        self.assertIn(old,original);target.write_text(original.replace(old,old.replace(',5,4,',',5,8,'),1))
        with self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_sieve(self.repository,{'raster-sieve-persistence'})
        target.write_text(original)


    def test_spi_requires_manual_nfs_full_oracle_archive_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-spi-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-spi-persistence', '--wait-protection-owners develop,manager', 'online-raster-spi-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600', 'online_raster_lineage.py prepare'), 'scripts/test/raster-spi-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'validate_scan(scanned,scan,identifier', 'view.source_scan_client', 'view.check_scan_inventory', 'ADDP_ONLINE_SPI_DEADLINE', 'raster.strict_sizes', 'raster.validate_target_item', 'view.collect_public_lineage', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'raster_spi', 'input.area', 'input.slope', 'input.source', 'output.save', 'source_bindings', 'archived_cogs', 'incomplete fixed SPI matrix', 'oracle_prepare', 'oracle_cleanup', 'all 66 calls and 833 full target checks are required', 'physical_verification_calls', 'full_target_checks', 'ADDP_ONLINE_SPI_ORACLE_ANCHOR_SHA256', 'query language rewrote stored failure', 'fixed_area_over_width_verified', 'no_slope_threshold_verified', "maximum=52 if name=='negative'", 'len(self.stages)>=113', "if fact['negative_pixels']", 'flat SPI must stay valid zero'), 'business/scripts/online-raster-spi-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'expected_inputs', 'context.prec=200', 'for odd in range(599,0,-2)', 'denominator=Decimal(odd)-x*x/denominator', 'Decimal(a)/d*tangents[b]', 'measurement_width', 'np.array_equal(actual,expected,equal_nan=True)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'nearest_overviews', 'int64.cog.tif', 'uint64.cog.tif', 'disjoint.cog.tif', 'zero-slope.cog.tif', 'archive_cogs', 'spi-cogs-manifest.json', 'previous archived COG changed', 'previous COG manifest inventory differs', 'archived COG byte identity differs', 'def prepare_oracle', 'def load_expected', 'def cleanup_oracle', 'oracle anchor is required', 'oracle cache hash changed', 'allow_pickle=False', 'joint_coverage_verified', 'metre_unit_verified', 'fixed_area_over_width_verified', 'no_slope_threshold_verified', 'legal_zero_verified', 'complete=valid', "band.GetUnitType()!='metre'", 'Decimal(a)/d*tangents[b]'), 'engines/geopython-workflow/test_online_spi_fixture.py': ('test_spi_persistence_real_gdal_fourteen_chains_exact_pixels_mask_and_original_cogs', 'test_spi_persistence_fifty_two_accurate_bilingual_failures_no_publication', 'test_spi_persistence_oracle_rejects_physical_corruption', 'one_ulp', 'test_spi_independent_oracle_rejects_wrong_semantics', 'width_multiplied', 'count_as_area', 'logarithm', 'tiny_threshold', 'test_spi_original_cog_archive_cannot_change_or_silently_repair', 'test_spi_worker_stdin_is_repository_independent_and_sources_remain_immutable', 'test_spi_cached_expectation_never_caches_actual_pixels_or_rebuilds_on_hit', 'test_spi_oracle_cache_poison_or_cross_scope_fails', 'test_spi_partial_oracle_preparation_always_has_an_owned_cleanup', 'zero_slope_nodata', 'negative_index', 'percent_not_divided'), 'Makefile': ('test-raster-spi-online-runner', 'test_online_spi_fixture.py', 'scripts/test/raster-spi-persistence-online_test.py', 'scripts/test/online-raster-spi-fixture_test.py', 'scripts/test/online-hosted-raster-spi-gate_test.py', 'test-raster-spi-preparation', 'RasterHostedSourcePreparation/raster-spi-persistence', 'test_spi_requires_manual_nfs_full_oracle_archive_and_regressions'), 'scripts/test/online-raster-spi-fixture_test.py': ('test_private_anchor_rejects_omission_tampering_and_cross_run_before_runtime', 'test_partial_host_preparation_cleanup_is_mandatory_and_bound'), 'scripts/test/raster-spi-persistence-online_test.py': ('test_complete_14_success_52_bilingual_failures_833_full_checks_and_archive', 'test_role_bound_lineage_rejects_swaps_missing_extra_duplicates_and_operations', 'test_signed_counts_empty_results_flags_and_original_cog_receipts_are_mandatory', 'test_oracle_failures_cleanup_and_preserve_first_failure', 'test_cache_and_timing_proofs_cannot_be_omitted_or_rebound')}
        for relative in ('scripts/test/online-gate.py','.github/workflows/online-t4-gates.yml',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_spi(self.repository,{'raster-spi-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_spi(self.repository,{'raster-spi-persistence'})
                target.write_text(original)
        for relative,fragment in self.contract_mutations([('business/scripts/online-raster-spi-fixture.py',"'degree.cog.tif':"),('scripts/test/raster-spi-persistence-online.py',"'slope_offset'")]):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original);target.write_text(original.replace(fragment,"'removed.cog.tif':"if fragment.endswith(':')else"'removed'",1))
            with self.subTest(matrix=relative),self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_spi(self.repository,{'raster-spi-persistence'})
            target.write_text(original)
        target=self.repository/'business/scripts/online-raster-spi-fixture.py';original=target.read_text()
        old="'degree.cog.tif':('area.tif','slope-degree.tif','degree','direct')"
        self.assertIn(old,original);target.write_text(original.replace(old,old.replace("'degree','direct'","'percent','direct'"),1))
        with self.assertRaises(CHECK.RegistrationError):CHECK.validate_raster_spi(self.repository,{'raster-spi-persistence'})
        target.write_text(original)


    def test_plan_curvature_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        required={
            '.github/workflows/online-t4-gates.yml':("inputs.suite != 'raster-plan-curvature-persistence'","if: github.event_name == 'workflow_dispatch' && inputs.suite == 'raster-plan-curvature-persistence'"),
            'scripts/test/online-hosted-raster-plan-curvature-gate.sh':('ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600','--suite raster-workflow','--mount','online-raster-plan-curvature-fixture.py stop'),
            'scripts/test/raster-plan-curvature-persistence-online.py':('raster.strict_sizes','raster.EDITOR_PERMISSIONS','case_inputs(name)','SubmittedLanguageClient','overview_count','query language rewrote stored failure','curvature_method','flat_zero_verified','zero_gradient_nodata_verified','mean_control_verified','mean_controls_equal','directional_identity_verified','directional_identity_pixels','profile_control_verified','tiny_gradient_verified','plan_distinction_verified','circle_verified','height_invariance_verified','plan_tangential_identity_verified','plan_tangential_identity_pixels','tangential_control_verified'),
            'business/scripts/online-raster-plan-curvature-fixture.py':('np.linalg.lstsq','np.linalg.solve','GDAL_TIFF_INTERNAL_MASK','small.cog.tif','1/metre','source file changed','full_check=True','semantic_masks','math.fsum','np.einsum','mean-default.cog.tif','mean-explicit.cog.tif','stationary.cog.tif','flat.cog.tif','profile-control.cog.tif','mode_controls','height-transformed.cog.tif','tangential-control.cog.tif','circle inverse radius','positive height scale and shift','saved plan and tangential relation','saved directional curvatures do not sum to twice the mean'),
            'engines/geopython-workflow/test_online_plan_curvature_fixture.py':('test_plan_curvature_persistence_real_gdal_fifteen_cog_chains_and_complete_pixels','test_plan_curvature_persistence_twenty_six_failures_no_publication','forced_centre'),
            'Makefile':('test_online_plan_curvature_fixture.py','test-raster-plan-curvature-online-runner','scripts/test/raster-plan-curvature-persistence-online_test.py','test_plan_curvature_requires_manual_nfs_full_pixels_and_regressions')}
        for relative in ('scripts/test/online-gate.py',*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        CHECK.validate_raster_plan_curvature(self.repository,{'raster-plan-curvature-persistence'})
        for relative,fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative;original=target.read_text()
            for fragment in fragments:
                self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
                with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_plan_curvature(self.repository,{'raster-plan-curvature-persistence'})
                target.write_text(original)

    def test_hand_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        required={'scripts/test/online-hosted-raster-hand-d8-gate.sh': ('source "$ROOT_DIR/scripts/utils/hosted-online.sh"', 'start_online_geopython_runtime', '--mount', '--suite raster-hand-d8-persistence', 'online_raster_lineage.py prepare', '--wait-protection-owners develop,manager', 'online-raster-hand-d8-fixture.py stop', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'), 'scripts/test/raster-hand-d8-persistence-online.py': ('raster.validate_identity', 'raster.EDITOR_PERMISSIONS', 'fixture.SOURCES', 'validate_scan(scanned,scan,identifier', 'raster.strict_sizes', 'raster.validate_target_item', 'fixture.artifact_expectation(name)', 'view.collect_public_lineage', 'view.source_scan_client', 'view.check_scan_inventory', 'ADDP_ONLINE_HAND_D8_DEADLINE', 'scan_ids(client)!=before_scans', 'source_edges(client', 'rasterize.check_physical(native,previous)', 'for name in fixture.TARGETS', 'for problem in FAILURES', "for language in ('zh-cn','en')", 'SubmittedLanguageClient', 'invalid_diagnostic', 'case_inputs(name)', 'stream_raster', 'stream_band', 'elevation_raster', 'elevation_band', 'elevation_unit', 'uphill_before', 'uphill_after', 'uphill_empty', 'mixed_original', 'non_increasing_elevation_verified', 'flat_zero_verified', 'first_hit_verified', 'unreachable_nodata_verified', 'river_zero_verified', 'metre_unit_verified', 'nearest_overviews_verified', 'archived_sources', 'archived_cogs', 'original source or COG archive size or SHA-256 differs'), 'business/scripts/online-raster-hand-d8-fixture.py': ('NFSExport', 'owned_root', 'expected_pixels', 'walked_paths', 'hand_evidence', 'SOURCE_UNITS', 'empty.cog.tif', 'invalid.cog.tif', 'feet.cog.tif', 'survey-feet.cog.tif', 'np.allclose(actual,expected,rtol=RTOL,atol=ATOL,equal_nan=True)', 'source file changed', 'runtime_workspaces_removed', 'GDAL_TIFF_INTERNAL_MASK', 'full_check=True', 'archive_files(source', 'archived bytes differ from independently verified file'), 'scripts/utils/online_nfs_fixture.py': ('root_squash', 'nfs_export_removed', 'owned_root'), 'engines/geopython-workflow/test_online_hand_d8_fixture.py': ('test_hand_d8_persistence_real_gdal_eight_cog_chains_and_complete_pixels', 'test_hand_d8_persistence_oracle_rejects_corruption', 'test_hand_d8_persistence_forty_two_failures_no_publication'), 'Makefile': ('test-raster-hand-d8-online-runner', 'test_online_hand_d8_fixture.py', 'scripts/test/raster-hand-d8-persistence-online_test.py', 'scripts/test/online-raster-hand-d8-fixture_test.py', 'scripts/test/online-hosted-raster-hand-d8-gate_test.py', 'test-raster-hand-d8-preparation', 'RasterHostedSourcePreparation/raster-hand-d8-persistence', 'test_hand_d8_requires_manual_nfs_full_pixels_and_regressions')}
        extras=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py')
        for relative in (*extras,*required):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-hand-d8-persistence'}
        CHECK.validate_raster_hand_d8_profile(self.repository,registered)
        fragments=[(extras[0],"inputs.suite != 'raster-hand-d8-persistence'"),(extras[0],'nfs-kernel-server nfs-common'),('Makefile','test-geopython-workflow:')]
        fragments.extend((p,fragment) for p,values in required.items() for fragment in values)
        for relative,fragment in self.contract_mutations(fragments):
            target=self.repository/relative;original=target.read_text();self.assertIn(fragment,original);target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(relative=relative,fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_hand_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_flow_length_upstream_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-flow-length-upstream-d8-gate.sh','scripts/test/raster-flow-length-upstream-d8-persistence-online.py',
            'business/scripts/online-raster-flow-length-upstream-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_flow_length_upstream_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-flow-length-upstream-d8-persistence'}
        CHECK.validate_raster_flow_length_upstream_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-flow-length-upstream-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-flow-length-upstream-d8-online-runner'),(paths[2],'test_online_flow_length_upstream_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],"'operator':'raster_flow_length_d8'"),(paths[4],"'method':'upstream_longest'"),(paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'distance_evidence'),(paths[5],'np.allclose(actual,expected,rtol=RTOL,atol=ATOL,equal_nan=True)'),(paths[4],'metre_unit_verified'),(paths[4],'source_edges(client'),(paths[4],'centre_steps_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'sources_zero'),(paths[4],'longest_path_verified'),(paths[4],'confluence_max_verified'),(paths[4],'outlets_receive_upstream'),(paths[5],'empty-length.cog.tif'),(paths[5],'feet-length.cog.tif'),(paths[5],'survey-feet-length.cog.tif'),(paths[5],'SOURCE_UNITS'),(paths[4],'fixture.artifact_expectation(name)'),(paths[6],'root_squash'),(paths[7],'test_flow_length_upstream_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_flow_length_upstream_d8_profile(self.repository,registered)
            target.write_text(original)
    def test_stream_order_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-stream-order-d8-gate.sh','scripts/test/raster-stream-order-d8-persistence-online.py',
            'business/scripts/online-raster-stream-order-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_stream_order_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-stream-order-d8-persistence'}
        CHECK.validate_raster_stream_order_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-stream-order-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-stream-order-d8-online-runner'),(paths[2],'test_online_stream_order_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'backward_oracle'),(paths[5],'order_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'strahler_verified'),(paths[4],'source_edges(client'),(paths[4],'stream_closure_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'case_inputs(name)'),(paths[4],'stream_raster'),(paths[4],'stream_band'),(paths[4],'confluence_verified'),(paths[4],'zero_background_verified'),(paths[5],'empty-order.cog.tif'),(paths[5],'invalid-order.cog.tif'),(paths[5],'binary_values'),(paths[4],'fixture.artifact_expectation(name)'),(paths[6],'root_squash'),(paths[7],'test_stream_order_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_stream_order_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_stream_shreve_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-stream-shreve-d8-gate.sh','scripts/test/raster-stream-shreve-d8-persistence-online.py',
            'business/scripts/online-raster-stream-shreve-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_stream_shreve_d8_fixture.py','scripts/utils/online_raster_lineage.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-stream-shreve-d8-persistence'}
        CHECK.validate_raster_stream_shreve_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-stream-shreve-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-stream-shreve-d8-online-runner'),(paths[2],'test_online_stream_shreve_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--suite raster-stream-shreve-d8-persistence'),(paths[4],'view.collect_public_lineage'),
                (paths[4],'ADDP_ONLINE_STREAM_SHREVE_D8_DEADLINE'),(paths[4],'metadata.cleanup()'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'headwater_walk_oracle'),(paths[5],'default-strahler.cog.tif'),(paths[5],'explicit-strahler.cog.tif'),(paths[5],'backward_oracle'),(paths[5],'order_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'independent_method_oracle_verified'),(paths[4],'headwater_conservation_verified'),(paths[4],'default_strahler_equivalent_verified'),(paths[4],'strahler_verified'),(paths[4],'source_edges(client'),(paths[4],'stream_closure_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'case_inputs(name)'),(paths[4],'stream_raster'),(paths[4],'stream_band'),(paths[4],'confluence_verified'),(paths[4],'zero_background_verified'),(paths[5],'empty-shreve.cog.tif'),(paths[5],'invalid-shreve.cog.tif'),(paths[5],'binary_values'),(paths[4],'fixture.artifact_expectation(name)'),(paths[4],'archived_sources'),(paths[4],'archived_cogs'),(paths[5],'archive_files(source'),(paths[6],'root_squash'),(paths[7],'test_stream_shreve_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_stream_shreve_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_stream_to_vector_d8_requires_manual_nfs_complete_edges_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'Makefile', 'scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', 'scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'scripts/utils/online_nfs_fixture.py', 'engines/geopython-workflow/test_online_stream_to_vector_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-stream-to-vector-d8-persistence'}
        CHECK.validate_raster_stream_to_vector_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations((('.github/workflows/online-t4-gates.yml', "inputs.suite != 'raster-stream-to-vector-d8-persistence'"), ('.github/workflows/online-t4-gates.yml', 'nfs-kernel-server nfs-common'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', 'source "$ROOT_DIR/scripts/utils/hosted-online.sh"'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', 'start_online_geopython_runtime'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', '--mount'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', '--suite raster-stream-to-vector-d8-persistence'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', 'online_raster_lineage.py prepare'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', '--wait-protection-owners develop,manager'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', 'online-raster-stream-to-vector-d8-fixture.py stop'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'), ('scripts/test/online-hosted-raster-stream-to-vector-d8-gate.sh', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'raster.validate_identity'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'raster.EDITOR_PERMISSIONS'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'fixture.SOURCES'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'validate_success(execution'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'vector_persistence.validate_item'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'validate_scan(scanned,scan,identifier'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'source_edges(client'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'scan_ids(client)!=before_scans'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'rasterize.check_physical(native,previous)'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'for name in fixture.TARGETS'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'for problem in FAILURES'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', "for language in ('zh-cn','en')"), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'SubmittedLanguageClient'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'invalid_diagnostic'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'case_inputs(name)'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'stream_raster'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'stream_band'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'elevation_unit'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'complete_geometry_attributes_verified'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'independent_edge_coverage_verified'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'terminal_confluence_verified'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'metre_lengths_verified'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'empty_schema_crs_verified'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'skipped_terminal_link_ids'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'RasterArtifact'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'NFSExport'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'owned_root'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'expected_lines'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'Counter(edges.items())'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'complete centre coordinates'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'Integer64'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'GetSpatialRef'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'source file changed'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'runtime_workspaces_removed'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'GDAL_TIFF_INTERNAL_MASK'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'isolated-streams.tif'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'mixed-streams.tif'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'foot.gpkg'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'survey.gpkg'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'empty.gpkg'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'invalid.gpkg'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'archived_sources'), ('scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'archived_geopackages'), ('business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'archive_files(source'), ('scripts/utils/online_nfs_fixture.py', 'root_squash'), ('scripts/utils/online_nfs_fixture.py', 'nfs_export_removed'), ('scripts/utils/online_nfs_fixture.py', 'owned_root'), ('engines/geopython-workflow/test_online_stream_to_vector_d8_fixture.py', 'test_stream_to_vector_d8_persistence_real_gdal_eight_gpkg_chains_and_complete_edges'), ('engines/geopython-workflow/test_online_stream_to_vector_d8_fixture.py', 'test_stream_to_vector_d8_persistence_oracle_rejects_corruption'), ('engines/geopython-workflow/test_online_stream_to_vector_d8_fixture.py', 'test_stream_to_vector_d8_persistence_twenty_precise_failures_no_publication'), ('Makefile', 'test-raster-stream-to-vector-d8-online-runner'), ('Makefile', 'test_online_stream_to_vector_d8_fixture.py'), ('Makefile', 'scripts/test/raster-stream-to-vector-d8-persistence-online_test.py'), ('Makefile', 'scripts/test/online-raster-stream-to-vector-d8-fixture_test.py'), ('Makefile', 'scripts/test/online-hosted-raster-stream-to-vector-d8-gate_test.py'), ('Makefile', 'test-raster-stream-to-vector-d8-preparation'), ('Makefile', 'RasterHostedSourcePreparation/raster-stream-to-vector-d8-persistence'), ('Makefile', 'test_stream_to_vector_d8_requires_manual_nfs_complete_edges_and_regressions'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_stream_to_vector_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_stream_link_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-stream-link-d8-gate.sh','scripts/test/raster-stream-link-d8-persistence-online.py',
            'business/scripts/online-raster-stream-link-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_stream_link_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-stream-link-d8-persistence'}
        CHECK.validate_raster_stream_link_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-stream-link-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-stream-link-d8-online-runner'),(paths[2],'test_online_stream_link_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),(paths[3],'--suite raster-stream-link-d8-persistence'),(paths[3],'online_raster_lineage.py prepare'),(paths[4],'view.source_scan_client'),(paths[4],'ADDP_ONLINE_STREAM_LINK_D8_DEADLINE'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'backward_oracle'),(paths[5],'walk_oracle'),(paths[5],'DIRECT_STARTS'),(paths[4],'start_order_verified'),(paths[4],'unique_coverage_verified'),(paths[5],'link_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'stream_links_verified'),(paths[4],'source_edges(client'),(paths[4],'stream_closure_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'case_inputs(name)'),(paths[4],'stream_raster'),(paths[4],'stream_band'),(paths[4],'confluence_verified'),(paths[4],'zero_background_verified'),(paths[5],'empty-links.cog.tif'),(paths[5],'invalid-links.cog.tif'),(paths[5],'binary_values'),(paths[4],'fixture.artifact_expectation(name)'),(paths[4],'archived_sources'),(paths[4],'archived_cogs'),(paths[5],'archive_files(source'),(paths[6],'root_squash'),(paths[7],'test_stream_link_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_stream_link_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_flow_accumulation_weighted_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-flow-accumulation-weighted-d8-gate.sh','scripts/test/raster-flow-accumulation-weighted-d8-persistence-online.py',
            'business/scripts/online-raster-flow-accumulation-weighted-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_flow_accumulation_weighted_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-flow-accumulation-weighted-d8-persistence'}
        CHECK.validate_raster_flow_accumulation_weighted_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-flow-accumulation-weighted-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-flow-accumulation-weighted-d8-online-runner'),(paths[2],'test_online_flow_accumulation_weighted_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),(paths[3],'--suite raster-flow-accumulation-weighted-d8-persistence'),(paths[3],'online_raster_lineage.py prepare'),(paths[4],'view.source_scan_client'),(paths[4],'view.collect_public_lineage'),(paths[4],'ADDP_ONLINE_FLOW_ACCUMULATION_WEIGHTED_D8_DEADLINE'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[4],'original source or COG archive size or SHA-256 differs'),(paths[5],'archived bytes differ from independently verified file'),
                (paths[5],'expected_pixels'),(paths[5],'walk_oracle'),(paths[5],'weighted_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'weighted_sum_verified'),(paths[4],'source_edges(client'),(paths[4],'self_exclusion_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'case_inputs(name)'),(paths[4],'weights_raster'),(paths[4],'weights_band'),(paths[4],'mass_balance_verified'),(paths[4],'valid_zero_verified'),(paths[4],'weight_unit_verified'),(paths[4],'all_ones_equivalent_verified'),(paths[5],'ones.cog.tif'),(paths[5],'invalid-weighted.cog.tif'),(paths[5],'weight_values'),(paths[4],'fixture.artifact_expectation(name)'),(paths[6],'root_squash'),(paths[7],'test_flow_accumulation_weighted_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_flow_accumulation_weighted_d8_profile(self.repository,registered)
            target.write_text(original)
    def test_watershed_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-watershed-d8-gate.sh','scripts/test/raster-watershed-d8-persistence-online.py',
            'business/scripts/online-raster-watershed-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_watershed_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-watershed-d8-persistence'}
        CHECK.validate_raster_watershed_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-watershed-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-watershed-d8-online-runner'),(paths[2],'test_online_watershed_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),(paths[3],'--suite raster-watershed-d8-persistence'),(paths[3],'online_raster_lineage.py prepare'),(paths[4],'view.source_scan_client'),(paths[4],'ADDP_ONLINE_WATERSHED_D8_DEADLINE'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'walk_oracle'),(paths[5],'watershed_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'watershed_verified'),(paths[4],'source_edges(client'),(paths[4],'point_self_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'case_inputs(name)'),(paths[4],'points_raster'),(paths[4],'points_band'),(paths[4],'point_ids_verified'),(paths[4],'unselected_zero_verified'),(paths[4],'unit_cleared_verified'),(paths[4],'nonnested_verified'),(paths[5],'reclass.cog.tif'),(paths[5],'dem-watershed.cog.tif'),(paths[5],'point_values'),(paths[4],'fixture.artifact_expectation(name)'),(paths[4],'archived_sources'),(paths[4],'archived_cogs'),(paths[5],'archive_files(source'),(paths[6],'root_squash'),(paths[7],'test_watershed_d8_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_watershed_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_subcatchments_d8_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-subcatchments-d8-gate.sh','scripts/test/raster-subcatchments-d8-persistence-online.py',
            'business/scripts/online-raster-subcatchments-d8-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_subcatchments_d8_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-subcatchments-d8-persistence'}
        CHECK.validate_raster_subcatchments_d8_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-subcatchments-d8-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-subcatchments-d8-online-runner'),(paths[2],'test_online_subcatchments_d8_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),(paths[3],'--suite raster-subcatchments-d8-persistence'),(paths[3],'online_raster_lineage.py prepare'),(paths[4],'view.source_scan_client'),(paths[4],'ADDP_ONLINE_SUBCATCHMENTS_D8_DEADLINE'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'walk_oracle'),(paths[5],'subcatchments_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'subcatchments_verified'),(paths[4],'source_edges(client'),(paths[4],'point_self_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'case_inputs(name)'),(paths[4],'points_raster'),(paths[4],'points_band'),(paths[4],'point_ids_verified'),(paths[4],'unselected_zero_verified'),(paths[4],'unit_cleared_verified'),(paths[4],'first_downstream_point_verified'),(paths[4],'disjoint_verified'),(paths[4],'partition_conservation_verified'),(paths[4],'nested_supported_verified'),(paths[4],'nonnested_reference_equal'),(paths[4],'full_nested'),(paths[4],'failure_task'),(paths[4],'raster_watershed_d8'),(paths[4],'raster_snap_pour_points'),(paths[5],'snap_oracle'),(paths[5],'SNAP_RADIUS'),(paths[5],'full-reference.cog.tif'),(paths[5],'nested.cog.tif'),(paths[5],'snapped.cog.tif'),(paths[5],'reclass.cog.tif'),(paths[5],'dem-subcatchments.cog.tif'),(paths[5],'point_values'),(paths[4],'fixture.artifact_expectation(name)'),(paths[4],'archived_sources'),(paths[4],'archived_cogs'),(paths[5],'archive_files(source'),(paths[6],'root_squash'),(paths[7],'test_subcatchments_d8_persistence_oracle_rejects_corruption'),(paths[7],'test_subcatchments_d8_stdin_worker_is_self_contained_in_empty_directory'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_subcatchments_d8_profile(self.repository,registered)
            target.write_text(original)

    def test_snap_pour_points_requires_manual_nfs_full_pixels_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-snap-pour-points-gate.sh','scripts/test/raster-snap-pour-points-persistence-online.py',
            'business/scripts/online-raster-snap-pour-points-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_snap_pour_points_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-snap-pour-points-persistence'}
        CHECK.validate_raster_snap_pour_points_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-snap-pour-points-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-snap-pour-points-online-runner'),(paths[2],'test_online_snap_pour_points_fixture.py'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),(paths[3],'--suite raster-snap-pour-points-persistence'),(paths[3],'online_raster_lineage.py prepare'),(paths[4],'view.source_scan_client'),(paths[4],'ADDP_ONLINE_SNAP_POUR_POINTS_DEADLINE'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'validate_scan(scanned,scan,identifier'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[5],'snap_oracle'),(paths[5],'snap_evidence'),(paths[5],'np.array_equal(actual,expected,equal_nan=True)'),(paths[4],'snap_verified'),(paths[4],'source_edges(client'),(paths[4],'radius_and_tie_verified'),(paths[4],'invalid_diagnostic'),(paths[4],'elevation_unit'),(paths[4],'SubmittedLanguageClient'),(paths[4],"for language in ('zh-cn','en')"),(paths[4],'case_inputs(name)'),(paths[4],'points_raster'),(paths[4],'points_band'),(paths[4],'point_ids_verified'),(paths[4],'unselected_zero_verified'),(paths[4],'unit_cleared_verified'),(paths[5],'reclass.cog.tif'),(paths[5],'dem-snap.cog.tif'),(paths[5],'point_values'),(paths[4],'fixture.artifact_expectation(name)'),(paths[4],'archived_sources'),(paths[4],'archived_cogs'),(paths[5],'archive_files(source'),(paths[6],'root_squash'),(paths[7],'test_snap_pour_points_persistence_oracle_rejects_corruption'),(paths[7],'test_snap_pour_points_worker_is_self_contained_without_repository_imports'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_snap_pour_points_profile(self.repository,registered)
            target.write_text(original)

    def test_statistics_percentile_requires_exact_readonly_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.STATISTICS_PERCENTILE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_statistics_percentile(self.repository, {'raster-statistics-percentile-workflow'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_statistics_percentile(self.repository, {'raster-statistics-percentile-workflow'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-statistics-percentile-fixture.py';original=target.read_text()
        for before,after in [("'percentiles': [33.3]", "'percentiles': [33.4]"), ("'percentile_object',", "'different',")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_statistics_percentile(self.repository, {'raster-statistics-percentile-workflow'})
            target.write_text(original)

    def test_statistics_percentiles_requires_exact_readonly_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.STATISTICS_PERCENTILES_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_statistics_percentiles(self.repository, {'raster-statistics-percentiles-workflow'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_statistics_percentiles(self.repository, {'raster-statistics-percentiles-workflow'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-statistics-percentiles-fixture.py';original=target.read_text()
        for before,after in [("[10, 33.3, 90]", "[10, 33.4, 90]"), ("'list_object',", "'different',")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_statistics_percentiles(self.repository, {'raster-statistics-percentiles-workflow'})
            target.write_text(original)

    def test_zonal_percentile_requires_exact_csv_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.ZONAL_PERCENTILE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_zonal_percentile(self.repository, {'raster-zonal-percentile-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_zonal_percentile(self.repository, {'raster-zonal-percentile-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-zonal-percentile-fixture.py';original=target.read_text()
        for before,after in [("33.3, 2)", "33.4, 2)"), ("'percentile_object',", "'different',")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_zonal_percentile(self.repository, {'raster-zonal-percentile-persistence'})
            target.write_text(original)

    def test_zonal_percentiles_requires_exact_csv_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.ZONAL_PERCENTILES_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_zonal_percentiles(self.repository, {'raster-zonal-percentiles-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_zonal_percentiles(self.repository, {'raster-zonal-percentiles-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-zonal-percentiles-fixture.py';original=target.read_text()
        for before,after in [("(0.,25.,33.3,50.,75.,100.)", "(0.,25.,33.4,50.,75.,100.)"), ("'list_null'", "'different'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_zonal_percentiles(self.repository, {'raster-zonal-percentiles-persistence'})
            target.write_text(original)

    def test_zonal_class_frequency_requires_exact_csv_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.ZONAL_CLASS_FREQUENCY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_zonal_class_frequency(self.repository, {'raster-zonal-class-frequency-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_zonal_class_frequency(self.repository, {'raster-zonal-class-frequency-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-zonal-class-frequency-fixture.py';original=target.read_text()
        for before,after in [("'summary-default'", "'frequency'"),("'method_empty'", "'missing_case'"),("'native.csv'", "'extra.csv'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_zonal_class_frequency(self.repository, {'raster-zonal-class-frequency-persistence'})
            target.write_text(original)

    def test_zonal_weighted_requires_exact_csv_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.ZONAL_WEIGHTED_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_zonal_weighted(self.repository, {'raster-zonal-weighted-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_zonal_weighted(self.repository, {'raster-zonal-weighted-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-zonal-weighted-fixture.py';original=target.read_text()
        for before,after in [("'scaled-weights.tif'", "'weights.tif'"), ("'percentile_conflict',", "'different',") ]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_zonal_weighted(self.repository, {'raster-zonal-weighted-persistence'})
            target.write_text(original)

    def test_zonal_weighted_stddev_requires_exact_csv_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.ZONAL_WEIGHTED_STDDEV_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_zonal_weighted_stddev(self.repository, {'raster-zonal-weighted-stddev-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_zonal_weighted_stddev(self.repository, {'raster-zonal-weighted-stddev-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-zonal-weighted-stddev-fixture.py';original=target.read_text()
        for before,after in [("'scaled-weights.tif'", "'weights.tif'"), ("'enabled_without_weights'", "'different'") ]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_zonal_weighted_stddev(self.repository, {'raster-zonal-weighted-stddev-persistence'})
            target.write_text(original)

    def test_vector_zonal_percentile_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VECTOR_ZONAL_PERCENTILE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_vector_zonal_percentile(self.repository, {'vector-zonal-percentile-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_vector_zonal_percentile(self.repository, {'vector-zonal-percentile-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-vector-zonal-percentile-fixture.py';original=target.read_text()
        for before,after in [("33.3,False,", "33.4,False,"), ("50,False,", "True,False,"), ("'percentile_object',", "'different',")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_percentile(self.repository, {'vector-zonal-percentile-persistence'})
            target.write_text(original)

    def test_vector_zonal_percentiles_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VECTOR_ZONAL_PERCENTILES_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_vector_zonal_percentiles(self.repository, {'vector-zonal-percentiles-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_vector_zonal_percentiles(self.repository, {'vector-zonal-percentiles-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-vector-zonal-percentiles-fixture.py';original=target.read_text()
        for before,after in [("(0.,25.,33.3,50.,75.,100.)", "(0.,25.,33.4,50.,75.,100.)"),("'list_null'", "'changed'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_percentiles(self.repository, {'vector-zonal-percentiles-persistence'})
            target.write_text(original)

    def test_sample_points_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.SAMPLE_POINTS_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_sample_points(self.repository, {'raster-sample-points-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_sample_points(self.repository, {'raster-sample-points-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-sample-points-fixture.py';original=target.read_text()
        for before,after in [("'values.tif','points.gpkg','direct'", "'values.tif','points.gpkg','classify'"),("'band_zero'", "'omitted_band'"),("'empty.gpkg'", "'extra.gpkg'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_sample_points(self.repository, {'raster-sample-points-persistence'})
            target.write_text(original)

    def test_sample_points_bilinear_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.SAMPLE_POINTS_BILINEAR_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_sample_points_bilinear(self.repository, {'raster-sample-points-bilinear-persistence'})
        gate = self.repository/'scripts/test/online-hosted-raster-sample-points-bilinear-gate.sh'
        original = gate.read_text()
        command = 'start_online_geopython_runtime "$RUNTIME_TAG"'
        gate.write_text(original.replace(command, command + ' --mount type=bind,source=/tmp/source,target=/data'))
        with self.assertRaisesRegex(CHECK.RegistrationError, 'Runtime must not bind fixture data'):
            CHECK.validate_sample_points_bilinear(self.repository, {'raster-sample-points-bilinear-persistence'})
        gate.write_text(original)
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_sample_points_bilinear(self.repository, {'raster-sample-points-bilinear-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-sample-points-bilinear-fixture.py';original=target.read_text()
        for before,after in [("'direct','bilinear'", "'direct','cell'"),("'method_null'", "'omitted_method'"),("'empty.gpkg'", "'extra.gpkg'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_sample_points_bilinear(self.repository, {'raster-sample-points-bilinear-persistence'})
            target.write_text(original)

    def test_raster_sample_lines_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.RASTER_SAMPLE_LINES_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_sample_lines(self.repository, {'raster-sample-lines-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_sample_lines(self.repository, {'raster-sample-lines-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-sample-lines-fixture.py';original=target.read_text()
        for before,after in [("'business-fid.gpkg'","'extra.gpkg'"),("'method_null'","'omitted_method'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_sample_lines(self.repository, {'raster-sample-lines-persistence'})
            target.write_text(original)
    def test_dem_elevation_profile_requires_manual_isolation_and_full_check_budget(self):
        source = Path(__file__).resolve().parents[2]
        files = ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml',
                 'scripts/test/online-hosted-raster-elevation-profile-gate.sh',
                 'business/scripts/online-raster-sample-lines-fixture.py',
                 'scripts/test/raster-sample-lines-persistence-online.py', 'scripts/utils/online_raster_lineage.py',
                 'engines/geopython-workflow/test_online_raster_sample_lines_fixture.py', 'Makefile')
        for relative in files:
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        suite = {'raster-elevation-profile-persistence'}
        CHECK.validate_raster_elevation_profile(self.repository, suite)
        tests = (
            (files[1], "&& inputs.suite != 'raster-elevation-profile-persistence'"),
            (files[2], '--elevation-profile'),
            (files[3], "'unit_conflict', 'unit_scale'"),
            (files[4], '(16,52,968,69,104)'),
            (files[5], "'raster-elevation-profile-persistence': 52"),
        )
        for filename, marker in tests:
            target = self.repository/filename
            original = target.read_text()
            with self.subTest(filename=filename, marker=marker):
                self.assertIn(marker, original)
                target.write_text(original.replace(marker, ' ' if filename == files[1] else "'omitted'", 1))
                try:
                    with self.assertRaises(CHECK.RegistrationError):
                        CHECK.validate_raster_elevation_profile(self.repository, suite)
                finally:
                    target.write_text(original)

    def test_interpolate_idw_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.INTERPOLATE_IDW_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_interpolate_idw(self.repository, {'raster-interpolate-idw-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_interpolate_idw(self.repository, {'raster-interpolate-idw-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-interpolate-idw-fixture.py';original=target.read_text()
        for before,after in [("'base.cog.tif'","'extra.gpkg'"),("'radius_zero'","'omitted_method'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_interpolate_idw(self.repository, {'raster-interpolate-idw-persistence'})
            target.write_text(original)
    def test_interpolate_idw_min_points_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.INTERPOLATE_IDW_MIN_POINTS_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_interpolate_idw_min_points(self.repository, {'raster-interpolate-idw-min-points-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_interpolate_idw_min_points(self.repository, {'raster-interpolate-idw-min-points-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-interpolate-idw-min-points-fixture.py';original=target.read_text()
        for before,after in [("'base.cog.tif'","'extra.gpkg'"),("'min_points_null'","'omitted_method'"),("4.,3)","4.,2)")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_interpolate_idw_min_points(self.repository, {'raster-interpolate-idw-min-points-persistence'})
            target.write_text(original)
    def test_interpolate_idw_max_points_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.INTERPOLATE_IDW_MAX_POINTS_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_interpolate_idw_max_points(self.repository, {'raster-interpolate-idw-max-points-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_interpolate_idw_max_points(self.repository, {'raster-interpolate-idw-max-points-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-interpolate-idw-max-points-fixture.py';original=target.read_text()
        for before,after in [("'base.cog.tif'","'extra.gpkg'"),("'max_points_null'","'omitted_method'"),("4.,2,2)","4.,2,3)"),("'ties.gpkg'","'changed.gpkg'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_interpolate_idw_max_points(self.repository, {'raster-interpolate-idw-max-points-persistence'})
            target.write_text(original)
    def test_interpolate_idw_power_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.INTERPOLATE_IDW_POWER_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_interpolate_idw_power(self.repository, {'raster-interpolate-idw-power-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_interpolate_idw_power(self.repository, {'raster-interpolate-idw-power-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-interpolate-idw-power-fixture.py';original=target.read_text()
        for before,after in [("'p2-default.cog.tif'","'extra.gpkg'"),("'power_null'","'power_omitted'"),("'points.gpkg', 4.0, 1, None, None)","'points.gpkg', 4.0, 1, None, 2)"),("10000.0","9999.0")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_interpolate_idw_power(self.repository, {'raster-interpolate-idw-power-persistence'})
            target.write_text(original)
    def test_point_density_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.POINT_DENSITY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_point_density(self.repository, {'raster-point-density-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_point_density(self.repository, {'raster-point-density-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-point-density-fixture.py';original=target.read_text()
        for before,after in [("'base.cog.tif'","'extra.gpkg'"),("'radius_null'","'radius_omitted'"),("4.)","5.)"),("'triplicated.gpkg'","'changed.gpkg'"),(".cog.tif',3)",".cog.tif',2)")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_point_density(self.repository, {'raster-point-density-persistence'})
            target.write_text(original)
    def test_line_density_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.LINE_DENSITY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_line_density(self.repository, {'raster-line-density-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_line_density(self.repository, {'raster-line-density-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-line-density-fixture.py';original=target.read_text()
        for before,after in [("'base.cog.tif'","'extra.gpkg'"),("'radius_null'","'radius_omitted'"),("4.0)","5.0)"),("'doubled.gpkg'","'changed.gpkg'"),("'zero_component'","'ordinary_multiline'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_line_density(self.repository, {'raster-line-density-persistence'})
            target.write_text(original)
    def test_line_density_weighted_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.LINE_DENSITY_WEIGHTED_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_line_density_weighted(self.repository, {'raster-line-density-weighted-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_line_density_weighted(self.repository, {'raster-line-density-weighted-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-line-density-weighted-fixture.py';original=target.read_text()
        for before,after in [("'omitted.cog.tif'","'extra.gpkg'"),("'field_null'","'field_omitted'"),("4.0, None)","5.0, None)"),("'replicated.gpkg'","'changed.gpkg'"),("'zero_component'","'ordinary_multiline'"),("'mass')","None)")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_line_density_weighted(self.repository, {'raster-line-density-weighted-persistence'})
            target.write_text(original)
        target=self.repository/'scripts/test/raster-line-density-weighted-persistence-online.py';original=target.read_text()
        for before,after in [("'field_bool':True","'field_bool':1"),("'field_null':None","'field_null':0")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(field=before),self.assertRaises(CHECK.RegistrationError):CHECK.validate_line_density_weighted(self.repository, {'raster-line-density-weighted-persistence'})
            target.write_text(original)

    def test_line_kernel_density_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.LINE_KERNEL_DENSITY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_line_kernel_density(self.repository, {'raster-line-kernel-density-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_line_kernel_density(self.repository, {'raster-line-kernel-density-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-line-kernel-density-fixture.py';original=target.read_text()
        for before,after in [("'uniform-default.cog.tif'","'extra.gpkg'"),("'method_null'","'method_omitted'"),("4.0, None, None)","5.0, None, None)"),("'replicated.gpkg'","'changed.gpkg'"),("'zero_component'","'ordinary_multiline'"),("'mass', 'quartic')","'mass', 'uniform')")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_line_kernel_density(self.repository, {'raster-line-kernel-density-persistence'})
            target.write_text(original)
        target=self.repository/'scripts/test/raster-line-kernel-density-persistence-online.py';original=target.read_text()
        for before,after in [("'field_bool':True","'field_bool':1"),("'field_null':None","'field_null':0")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(field=before),self.assertRaises(CHECK.RegistrationError):CHECK.validate_line_kernel_density(self.repository, {'raster-line-kernel-density-persistence'})
            target.write_text(original)

        target=self.repository/'scripts/test/raster-line-kernel-density-persistence-online.py';original=target.read_text()
        for before,after in [("'method_true': True","'method_true': 1"),("'method_null': None","'method_null': 'uniform'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(method=before),self.assertRaises(CHECK.RegistrationError):CHECK.validate_line_kernel_density(self.repository, {'raster-line-kernel-density-persistence'})
            target.write_text(original)

    def test_point_kernel_density_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.POINT_KERNEL_DENSITY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_point_kernel_density(self.repository, {'raster-point-kernel-density-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_point_kernel_density(self.repository, {'raster-point-kernel-density-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-point-kernel-density-fixture.py';original=target.read_text()
        for before,after in [("'base.cog.tif'","'extra.gpkg'"),("'method_null'","'method_omitted'"),("4.,'quartic')","4.,'uniform')"),("'default-uniform.cog.tif'","'changed.cog.tif'"),(".cog.tif',3)",".cog.tif',2)")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_point_kernel_density(self.repository, {'raster-point-kernel-density-persistence'})
            target.write_text(original)
    def test_point_density_weighted_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.POINT_DENSITY_WEIGHTED_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_point_density_weighted(self.repository, {'raster-point-density-weighted-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_point_density_weighted(self.repository, {'raster-point-density-weighted-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-point-density-weighted-fixture.py';original=target.read_text()
        for before,after in [("'uniform-mixed.cog.tif'","'extra.gpkg'"),("'uniform_field_null'","'uniform_field_omitted'"),("'mass'","'wrong_mass'"),("8)","7)")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_point_density_weighted(self.repository, {'raster-point-density-weighted-persistence'})
            target.write_text(original)
    def test_focal_percentiles_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.FOCAL_PERCENTILES_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_focal_percentiles(self.repository, {'raster-focal-percentiles-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_focal_percentiles(self.repository, {'raster-focal-percentiles-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-percentiles-fixture.py';original=target.read_text()
        for before,after in [("'square3.cog.tif'","'extra.gpkg'"),("'list_missing'","'omitted_method'"),("PERCENTILES=[0.,25.,33.3,50.,75.,100.]","PERCENTILES=[0.,50.,100.]")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_focal_percentiles(self.repository, {'raster-focal-percentiles-persistence'})
            target.write_text(original)
    def test_vector_zonal_class_frequency_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VECTOR_ZONAL_CLASS_FREQUENCY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_vector_zonal_class_frequency(self.repository, {'vector-zonal-class-frequency-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_vector_zonal_class_frequency(self.repository, {'vector-zonal-class-frequency-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-vector-zonal-class-frequency-fixture.py';original=target.read_text()
        for before,after in [("'business-fid.gpkg'","'extra.gpkg'"),("'method_null'","'omitted_method'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_class_frequency(self.repository, {'vector-zonal-class-frequency-persistence'})
            target.write_text(original)

    def test_vector_zonal_weighted_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VECTOR_ZONAL_WEIGHTED_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_vector_zonal_weighted(self.repository, {'vector-zonal-weighted-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_vector_zonal_weighted(self.repository, {'vector-zonal-weighted-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-vector-zonal-weighted-fixture.py';original=target.read_text()
        for before,after in [("'scaled-weights.tif'", "'weights.tif'"), ("'percentile_conflict',", "'different',") ]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_weighted(self.repository, {'vector-zonal-weighted-persistence'})
            target.write_text(original)

    def test_vector_zonal_weighted_stddev_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VECTOR_ZONAL_WEIGHTED_STDDEV_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_vector_zonal_weighted_stddev(self.repository, {'vector-zonal-weighted-stddev-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_vector_zonal_weighted_stddev(self.repository, {'vector-zonal-weighted-stddev-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-vector-zonal-weighted-stddev-fixture.py';original=target.read_text()
        for before,after in [("'scaled-weights.tif'", "'weights.tif'"), ("'enabled_without_weights'", "'different'") ]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_weighted_stddev(self.repository, {'vector-zonal-weighted-stddev-persistence'})
            target.write_text(original)

    def test_vector_zonal_area_weighted_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VECTOR_ZONAL_AREA_WEIGHTED_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_vector_zonal_area_weighted(self.repository, {'vector-zonal-area-weighted-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_vector_zonal_area_weighted(self.repository, {'vector-zonal-area-weighted-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-vector-zonal-area-weighted-fixture.py';original=target.read_text()
        for before,after in [("'survey.tif'", "'foot.tif'"), ("'weight_pair'", "'different'") ]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_area_weighted(self.repository, {'vector-zonal-area-weighted-persistence'})
            target.write_text(original)

    def test_vector_zonal_area_weighted_stddev_requires_exact_gpkg_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VECTOR_ZONAL_AREA_WEIGHTED_STDDEV_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_vector_zonal_area_weighted_stddev(self.repository, {'vector-zonal-area-weighted-stddev-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_vector_zonal_area_weighted_stddev(self.repository, {'vector-zonal-area-weighted-stddev-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-vector-zonal-area-weighted-stddev-fixture.py';original=target.read_text()
        for before,after in [("'survey.tif'", "'foot.tif'"), ("'weight_pair'", "'different'") ]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_zonal_area_weighted_stddev(self.repository, {'vector-zonal-area-weighted-stddev-persistence'})
            target.write_text(original)

    def test_variety_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.VARIETY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_variety(self.repository, {'raster-focal-variety-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_variety(self.repository, {'raster-focal-variety-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-variety-fixture.py';original=target.read_text()
        for before,after in [("5,'variety',None", "4,'variety',None"),("'positive_unsafe'", "'omitted_unsafe'"),("50,'direct'", "True,'direct'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_variety(self.repository, {'raster-focal-variety-persistence'})
            target.write_text(original)

    def test_circle_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.CIRCLE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_circle(self.repository, {'raster-focal-circle-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_circle(self.repository, {'raster-focal-circle-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-circle-fixture.py';original=target.read_text()
        for before,after in [("5.000000000000001", "5.000000000000002"),("'radius_missing'", "'omitted_radius'"),("25.,'direct'", "True,'direct'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_circle(self.repository, {'raster-focal-circle-persistence'})
            target.write_text(original)

    def test_orthogonal_circle_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.ORTHOGONAL_CIRCLE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_circle_orthogonal(self.repository, {'raster-focal-circle-orthogonal-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_circle_orthogonal(self.repository, {'raster-focal-circle-orthogonal-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-circle-orthogonal-fixture.py';original=target.read_text()
        for before,after in [("25.000000000000004", "25.000000000000007"),("'radius_missing'", "'omitted_radius'"),("25.,'direct'", "True,'direct'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_circle_orthogonal(self.repository, {'raster-focal-circle-orthogonal-persistence'})
            target.write_text(original)

    def test_weighted_circle_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.WEIGHTED_CIRCLE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_circle_weighted(self.repository, {'raster-focal-circle-weighted-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_circle_weighted(self.repository, {'raster-focal-circle-weighted-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-circle-weighted-fixture.py';original=target.read_text()
        for before,after in [("3.9999999999999996", "3.999999999999999"), ("'radius_missing'", "'omitted_radius'"),
                             ("[1, 0, 3]", "[3, 0, 1]"), ("'control-mean.cog.tif'),", "'control-sum.cog.tif'),")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_circle_weighted(self.repository, {'raster-focal-circle-weighted-persistence'})
            target.write_text(original)
        target = self.repository/'scripts/test/raster-focal-circle-weighted-persistence-online.py'
        original = target.read_text()
        target.write_text(original.replace("'band_fraction': 'band'", "'band_zero': 'band'", 1))
        with self.assertRaisesRegex(CHECK.RegistrationError, '14 entry and 58 focal rejection split changed'):
            CHECK.validate_raster_focal_circle_weighted(self.repository, {'raster-focal-circle-weighted-persistence'})

    def test_square_seven_requires_actual_controls_exact_counts_and_manual_isolation(self):
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml',
                         *CHECK.SQUARE_SEVEN_REQUIRED):
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(SCRIPT.parents[2] / relative, target)
        suite = {'raster-focal-square-seven-persistence'}
        CHECK.validate_focal_square_seven(self.repository, suite)
        changes = (
            ('.github/workflows/online-t4-gates.yml',
             "&& inputs.suite != 'raster-focal-square-seven-persistence'", ''),
            ('scripts/test/raster-focal-square-seven-persistence-online.py', 'full_checks != 1251', 'full_checks != 1250'),
            ('business/scripts/online-raster-focal-square-seven-fixture.py',
             "'weighted_mean', 'ones', False", "'weighted_mean', 'asymmetric', False"),
        )
        for relative, before, after in changes:
            target = self.repository / relative
            original = target.read_text()
            self.assertIn(before, original)
            target.write_text(original.replace(before, after, 1))
            with self.subTest(relative=relative), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_focal_square_seven(self.repository, suite)
            target.write_text(original)

    def test_boundary_two_rounds_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.TWO_ROUND_BOUNDARY_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_boundary_clean_two_rounds(self.repository, {'raster-boundary-clean-two-rounds-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_boundary_clean_two_rounds(self.repository, {'raster-boundary-clean-two-rounds-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-boundary-clean-two-rounds-fixture.py';original=target.read_text()
        for before,after in [("('change.tif', None, 'direct')", "('change.tif', 1, 'direct')"),
                             ("'rounds_false': False", "'rounds_false': 0"),
                             ("(510, 510, 0.)", "(510, 509, 0.)")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_boundary_clean_two_rounds(self.repository, {'raster-boundary-clean-two-rounds-persistence'})
            target.write_text(original)

    def test_region_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.REGION_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_region_group(self.repository, {'raster-region-group-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_region_group(self.repository, {'raster-region-group-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-region-group-fixture.py';original=target.read_text()
        for before,after in [("'values.tif',4,'direct'", "'values.tif',8,'direct'"),("'band_zero'", "'omitted_band'"),("'stats-eight.csv'", "'extra.csv'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_region_group(self.repository, {'raster-region-group-persistence'})
            target.write_text(original)

    def test_weighted_mean_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.WEIGHTED_MEAN_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_weighted_mean(self.repository, {'raster-focal-weighted-mean-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_weighted_mean(self.repository, {'raster-focal-weighted-mean-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-weighted-mean-fixture.py';original=target.read_text()
        for before,after in [("'values.tif',3,'weighted_mean','asymmetric-3'", "'values.tif',5,'weighted_mean','asymmetric-3'"),("'weights_missing'", "'omitted_missing'"),("[0,1,2],[3,0,5]", "[1,1,2],[3,0,5]")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_weighted_mean(self.repository, {'raster-focal-weighted-mean-persistence'})
            target.write_text(original)

    def test_weighted_stddev_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.WEIGHTED_STDDEV_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_weighted_stddev(self.repository, {'raster-focal-weighted-stddev-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_weighted_stddev(self.repository, {'raster-focal-weighted-stddev-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-weighted-stddev-fixture.py';original=target.read_text()
        for before,after in [("'values.tif',3,'weighted_stddev','asymmetric-3'", "'values.tif',5,'weighted_stddev','asymmetric-3'"),("'weights_missing'", "'omitted_missing'"),("[0,1,2],[3,0,5]", "[1,1,2],[3,0,5]")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_weighted_stddev(self.repository, {'raster-focal-weighted-stddev-persistence'})
            target.write_text(original)

    def test_weighted_sum_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.WEIGHTED_SUM_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_focal_weighted_sum(self.repository, {'raster-focal-weighted-sum-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_focal_weighted_sum(self.repository, {'raster-focal-weighted-sum-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-focal-weighted-sum-fixture.py';original=target.read_text()
        for before,after in [("'values.tif',3,'weighted_sum','asymmetric-3'", "'values.tif',5,'weighted_sum','asymmetric-3'"),("'weights_missing'", "'omitted_missing'"),("[0,1,2],[3,0,5]", "[1,1,2],[3,0,5]"),("'scaled-3.cog.tif',8)", "'scaled-3.cog.tif',1)")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_weighted_sum(self.repository, {'raster-focal-weighted-sum-persistence'})
            target.write_text(original)

    def test_proximity_rectangular_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.PROXIMITY_RECTANGULAR_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_proximity_rectangular(self.repository, {'raster-proximity-rectangular-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_proximity_rectangular(self.repository, {'raster-proximity-rectangular-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-proximity-rectangular-fixture.py';original=target.read_text()
        for before,after in [("('wide.tif',2,[1])", "('wide.tif',1,[1])"),("'band_zero'", "'omitted_zero'"),("'square-foot.cog.tif'", "'missing-square.cog.tif'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_proximity_rectangular(self.repository, {'raster-proximity-rectangular-persistence'})
            target.write_text(original)

    def test_proximity_orthogonal_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.PROXIMITY_ORTHOGONAL_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_proximity_orthogonal(self.repository, {'raster-proximity-orthogonal-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_proximity_orthogonal(self.repository, {'raster-proximity-orthogonal-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-proximity-orthogonal-fixture.py';original=target.read_text()
        for before,after in [("('wide.tif', 2, [1])", "('wide.tif', 1, [1])"),("'band_zero'", "'omitted_zero'"),("'square-foot.cog.tif'", "'missing-square.cog.tif'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_proximity_orthogonal(self.repository, {'raster-proximity-orthogonal-persistence'})
            target.write_text(original)

    def test_protected_sieve_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.PROTECTED_SIEVE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_sieve_protected(self.repository, {'raster-sieve-protected-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_sieve_protected(self.repository, {'raster-sieve-protected-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-sieve-protected-fixture.py';original=target.read_text()
        for before,after in [("(9,0),'direct'", "(0,9),'direct'"),("'protected_null'", "'omitted_null'"),("None,'direct'", "(),'direct'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_sieve_protected(self.repository, {'raster-sieve-protected-persistence'})
            target.write_text(original)

    def test_area_sieve_requires_exact_cog_matrix_budget_and_regressions(self):
        source = Path(__file__).resolve().parents[2]
        required = CHECK.AREA_SIEVE_REQUIRED
        for relative in ('scripts/test/online-gate.py', '.github/workflows/online-t4-gates.yml', *required):
            target = self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/relative,target)
        CHECK.validate_raster_sieve_area(self.repository, {'raster-sieve-area-persistence'})
        for relative, fragments in self.contract_mutation_requirements(required).items():
            target=self.repository/relative; original=target.read_text()
            for fragment in fragments:
                target.write_text(original.replace(fragment, 'omitted'))
                with self.subTest(relative=relative,fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_sieve_area(self.repository, {'raster-sieve-area-persistence'})
                target.write_text(original)
        target=self.repository/'business/scripts/online-raster-sieve-area-fixture.py';original=target.read_text()
        for before,after in [("('classes.tif', 30.0, 4, (7, 9), 'direct')", "('classes.tif', 31.0, 4, (7, 9), 'direct')"),("'threshold_missing'", "'omitted_missing'"),("'pixels'", "'direct'")]:
            self.assertIn(before,original);target.write_text(original.replace(before,after,1))
            with self.subTest(matrix=before),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_sieve_area(self.repository, {'raster-sieve-area-persistence'})
            target.write_text(original)

    def test_band_recommendation_requires_manual_nfs_readonly_oif_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'scripts/test/online-hosted-raster-band-recommendation-gate.sh', 'scripts/test/raster-band-recommendation-workflow-online.py', 'business/scripts/online-raster-band-recommendation-fixture.py', 'scripts/utils/online_nfs_fixture.py', 'engines/geopython-workflow/test_online_band_recommendation_fixture.py', 'Makefile')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-band-recommendation-workflow'}
        CHECK.validate_raster_band_recommendation_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations((('.github/workflows/online-t4-gates.yml', "inputs.suite != 'raster-band-recommendation-workflow'"), ('.github/workflows/online-t4-gates.yml', 'nfs-kernel-server nfs-common'), ('Makefile', 'test_online_band_recommendation_fixture.py'), ('scripts/test/online-hosted-raster-band-recommendation-gate.sh', 'source "$ROOT_DIR/scripts/utils/hosted-online.sh"'), ('scripts/test/online-hosted-raster-band-recommendation-gate.sh', 'start_online_geopython_runtime'), ('scripts/test/online-hosted-raster-band-recommendation-gate.sh', '--mount'), ('scripts/test/raster-band-recommendation-workflow-online.py', 'raster.validate_identity'), ('scripts/test/raster-band-recommendation-workflow-online.py', 'raster.EDITOR_PERMISSIONS'), ('scripts/test/raster-band-recommendation-workflow-online.py', 'raster.transient_result'), ('business/scripts/online-raster-band-recommendation-fixture.py', 'NFSExport'), ('business/scripts/online-raster-band-recommendation-fixture.py', 'owned_root'), ('business/scripts/online-raster-band-recommendation-fixture.py', 'expected_result'), ('scripts/utils/online_nfs_fixture.py', 'root_squash'), ('scripts/utils/online_nfs_fixture.py', 'nfs_export_removed'), ('scripts/utils/online_nfs_fixture.py', 'owned_root'), ('engines/geopython-workflow/test_online_band_recommendation_fixture.py', 'test_band_recommendation_fixture_complete_sources_and_full_product_object'), ('engines/geopython-workflow/test_online_band_recommendation_fixture.py', 'test_band_recommendation_fixture_object_comparison_is_complete_and_strict'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_band_recommendation_profile(self.repository,registered)
            target.write_text(original)

    def test_nibble_capacity_requires_manual_limits_disk_and_full_oracle(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'Makefile',
                 'scripts/test/online-hosted-raster-nibble-capacity-gate.sh',
                 'scripts/test/raster-nibble-capacity-online.py', 'business/scripts/online-raster-nibble-capacity-fixture.py',
                 'engines/geopython-workflow/test_online_nibble_capacity_fixture.py',
                 'system/backend/cmd/online-test-fixture/main.go', 'system/backend/cmd/online-test-fixture/main_test.go')
        for relative in paths:
            target = self.repository/relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source/relative, target)
        registered = {'raster-nibble-capacity'}
        CHECK.validate_raster_nibble_capacity_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite != 'raster-nibble-capacity'"),
                (paths[3], '--suite raster-nibble-capacity'),
                (paths[3], '--cpus 4 --memory 2g --memory-swap 2g'),
                (paths[3], 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=10800'), (paths[3], 'TMPDIR='),
                (paths[4], 'raster.strict_sizes'), (paths[4], 'capacity.validate_measurement'),
                (paths[4], 'validate_disk'), (paths[5], 'expected_block'),
                (paths[5], 'running*size**2*64'), (paths[6], 'test_capacity_analytical_oracle_matches_original_donor_bruteforce'),
                (paths[7], 'case "raster-workflow", "raster-nibble-capacity", "raster-slope-orthogonal-persistence", "raster-sight-orthogonal-persistence":'),
                (paths[8], 'TestNibbleCapacityRetainsExactlyTheOrdinaryRasterPermissions'))):
            target = self.repository/relative; original = target.read_text()
            target.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_nibble_capacity_profile(self.repository, registered)
            target.write_text(original)

    def test_nibble_requires_manual_nfs_exact_donors_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'scripts/test/online-hosted-raster-nibble-gate.sh', 'scripts/test/raster-nibble-persistence-online.py', 'business/scripts/online-raster-nibble-fixture.py', 'scripts/utils/online_nfs_fixture.py', 'engines/geopython-workflow/test_online_nibble_fixture.py', 'Makefile')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-nibble-persistence'}
        CHECK.validate_raster_nibble_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations((('.github/workflows/online-t4-gates.yml', "inputs.suite != 'raster-nibble-persistence'"), ('.github/workflows/online-t4-gates.yml', 'nfs-kernel-server nfs-common'), ('Makefile', 'test_online_nibble_fixture.py'), ('scripts/test/online-hosted-raster-nibble-gate.sh', 'source "$ROOT_DIR/scripts/utils/hosted-online.sh"'), ('scripts/test/online-hosted-raster-nibble-gate.sh', 'start_online_geopython_runtime'), ('scripts/test/online-hosted-raster-nibble-gate.sh', '--mount'), ('scripts/test/raster-nibble-persistence-online.py', 'raster.validate_identity'), ('scripts/test/raster-nibble-persistence-online.py', 'raster.EDITOR_PERMISSIONS'), ('scripts/test/raster-nibble-persistence-online.py', 'fixture.SOURCES'), ('business/scripts/online-raster-nibble-fixture.py', 'NFSExport'), ('business/scripts/online-raster-nibble-fixture.py', 'owned_root'), ('business/scripts/online-raster-nibble-fixture.py', 'expected_pixels'), ('scripts/utils/online_nfs_fixture.py', 'root_squash'), ('scripts/utils/online_nfs_fixture.py', 'nfs_export_removed'), ('scripts/utils/online_nfs_fixture.py', 'owned_root'), ('engines/geopython-workflow/test_online_nibble_fixture.py', 'test_nibble_persistence_real_gdal_three_cog_chains_and_complete_pixels'), ('engines/geopython-workflow/test_online_nibble_fixture.py', 'test_nibble_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_nibble_profile(self.repository,registered)
            target.write_text(original)

    def test_focal_requires_manual_nfs_identity_strict_sizes_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-focal-statistics-gate.sh','scripts/test/raster-focal-statistics-persistence-online.py',
            'business/scripts/online-raster-focal-statistics-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_raster_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-focal-statistics-persistence'}
        CHECK.validate_raster_focal_statistics_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-focal-statistics-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-focal-statistics-online-runner'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'triggered_by'),
                (paths[4],'raster.strict_sizes'),(paths[4],'full_pixel_and_mask_verification'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'expected_pixels'),(paths[6],'root_squash'),(paths[7],'test_focal_persistence_oracle_rejects_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_focal_statistics_profile(self.repository,registered)
            target.write_text(original)

    def test_zonal_requires_manual_nfs_identity_complete_csv_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-raster-zonal-statistics-gate.sh','scripts/test/raster-zonal-statistics-persistence-online.py',
            'business/scripts/online-raster-zonal-statistics-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_raster_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'raster-zonal-statistics-persistence'}
        CHECK.validate_raster_zonal_statistics_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'raster-zonal-statistics-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'test-raster-zonal-statistics-online-runner'),
                (paths[3],'ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600'),(paths[3],'--mount'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[4],'triggered_by'),
                (paths[4],'validate_preview'),(paths[4],'validate_item'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[5],'validate_records'),(paths[6],'root_squash'),(paths[7],'test_zonal_persistence_oracle_rejects_csv_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_zonal_statistics_profile(self.repository,registered)
            target.write_text(original)

    def test_rasterize_requires_manual_nfs_identity_strict_sizes_and_regressions(self):
        source=SCRIPT.parents[2]
        paths=('.github/workflows/online-t4-gates.yml','scripts/test/online-gate.py','Makefile',
            'scripts/test/online-hosted-vector-rasterize-gate.sh','scripts/test/vector-rasterize-persistence-online.py',
            'business/scripts/online-vector-rasterize-fixture.py','scripts/utils/online_nfs_fixture.py',
            'engines/geopython-workflow/test_online_raster_fixture.py')
        for relative in paths:
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(source/relative,target)
        registered={'vector-rasterize-persistence'}
        CHECK.validate_vector_rasterize_profile(self.repository,registered)
        for relative,fragment in self.contract_mutations(((paths[0],"inputs.suite != 'vector-rasterize-persistence'"),
                (paths[0],'nfs-kernel-server nfs-common'),(paths[2],'online-vector-rasterize-fixture_test.py'),
                (paths[2],'test-vector-rasterize-online-runner'),
                (paths[3],'--wait-protection-owners develop,manager'),(paths[3],'--mount'),
                (paths[4],'raster.strict_sizes'),(paths[4],'triggered_by'),(paths[4],'scan_ids(client)!=before_scans'),
                (paths[6],'root_squash'),(paths[7],'test_rasterize_persistence_oracle_rejects_real_file_corruption'))):
            target=self.repository/relative;original=target.read_text();target.write_text(original.replace(fragment,'omitted'))
            with self.subTest(fragment=fragment),self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_rasterize_profile(self.repository,registered)
            target.write_text(original)

    def test_contour_requires_manual_nfs_identity_and_registered_regressions(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'Makefile',
                 'scripts/test/online-hosted-raster-contour-gate.sh', 'scripts/test/raster-contour-persistence-online.py',
                 'business/scripts/online-raster-contour-fixture.py', 'engines/geopython-workflow/test_online_raster_fixture.py', 'scripts/utils/online_nfs_fixture.py', 'scripts/utils/online_vector_persistence.py')
        for relative in paths:
            target = self.repository / relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        registered = {'raster-contour-persistence'}
        CHECK.validate_raster_contour_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite != 'raster-contour-persistence'"),
                (paths[0], 'nfs-kernel-server nfs-common'), (paths[2], 'online-raster-contour-fixture_test.py'),
                (paths[3], '--wait-protection-owners develop,manager'), (paths[3], '--mount'),
                (paths[8], 'triggered_by'), (paths[7], 'root_squash'), (paths[6], 'test_contour_persistence_oracle_rejects_real_file_corruption'))):
            target = self.repository / relative; original = target.read_text(); target.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_contour_profile(self.repository, registered)
            target.write_text(original)

    def test_polygonize_requires_manual_nfs_identity_and_registered_regressions(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'Makefile',
                 'scripts/test/online-hosted-raster-polygonize-gate.sh', 'scripts/test/raster-polygonize-persistence-online.py',
                 'business/scripts/online-raster-polygonize-fixture.py', 'engines/geopython-workflow/test_online_raster_fixture.py', 'scripts/utils/online_nfs_fixture.py', 'scripts/utils/online_vector_persistence.py')
        for relative in paths:
            target = self.repository / relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        registered = {'raster-polygonize-persistence'}
        CHECK.validate_raster_polygonize_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite != 'raster-polygonize-persistence'"),
                (paths[0], 'nfs-kernel-server nfs-common'), (paths[2], 'online-raster-polygonize-fixture_test.py'),
                (paths[3], '--wait-protection-owners develop,manager'), (paths[3], '--mount'),
                (paths[8], 'triggered_by'), (paths[7], 'root_squash'), (paths[6], 'test_polygonize_persistence_oracle_rejects_real_file_corruption'))):
            target = self.repository / relative; original = target.read_text(); target.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_polygonize_profile(self.repository, registered)
            target.write_text(original)

    def test_topology_requires_manual_nfs_identity_and_regressions(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py', 'Makefile',
            'scripts/test/online-hosted-topology-gate.sh', 'scripts/test/vector-topology-persistence-online.py',
            'business/scripts/online-vector-topology-fixture.py', 'scripts/utils/online_nfs_fixture.py',
            'console/frontend/e2e/online/vector-topology-persistence.spec.js', 'system/backend/cmd/online-test-fixture/main.go',
            'engines/geopython-workflow/test_topology_operators.py',
            'manager/frontend/e2e/geometry-preview-support.js', 'manager/frontend/tests/previewGeometryWire.test.js',
            'manager/frontend/e2e/geometry-preview-coordinate.js',
            'scripts/test/vector-topology-persistence-online_test.py', '.github/workflows/platform-ci.yml', 'scripts/test/online-hosted-topology-gate_test.py', 'scripts/test/online-vector-topology-fixture_test.py')
        for relative in paths:
            target = self.repository / relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        registered = {'vector-topology-persistence'}
        CHECK.validate_vector_topology_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite != 'vector-topology-persistence'"),
            (paths[0], '          - workflow-process-failure'), (paths[3], 'workflow-process-failure|vertex-extraction'),
            (paths[4], 'def validate_process_failure('), (paths[7], 'topology-workflow-process-browser-raw.json'),
            (paths[0], '          - polygon-components'), (paths[3], '|polygon-components)'),
            (paths[5], 'def components_features('), (paths[4], 'def components_definition('),
            (paths[7], 'assertComponentsPolygonPixels('), (paths[8], 'case "geometry-difference", "polygon-adjacency", "polygon-components", "intersection-overlay", "line-nodes", "vertex-extraction", "polygon-dissolve":'),
            (paths[9], 'test_polygon_components_t4_one_save_six_readonly_refusals_independent_ogr'),
            (paths[0], '          - polygon-adjacency'), (paths[3], '|polygon-adjacency|'),
            (paths[4], 'def adjacency_definition('), (paths[4], 'class _FilePublication:'), (paths[4], 'def run_prepared_file_scenario('), (paths[5], 'FILE_PUBLICATION_CASES=(DIFFERENCE_CASE,ADJACENCY_CASE,COMPONENTS_CASE,OVERLAY_CASE)'), (paths[13], 'test_adjacency_missing_initializer_or_wrong_case_never_uses_legacy_scan_route'), (paths[4], "'input_nodes':('load_source',)"),
            (paths[5], 'ADJACENCY_FAILURES'), (paths[5], 'def adjacency_features('),
            (paths[7], 'shared_edge_pixels'), (paths[9], 'test_adjacency_t4_one_save_four_readonly_refusals_independent_ogr'),
            (paths[13], 'class AdjacencyBrowserRawTest'), (paths[15], 'test_adjacency_case_is_bound_without_old_business_or_capacity'), (paths[16], 'class AdjacencyFixtureTest'),
            (paths[0], 'nfs-kernel-server nfs-common'), (paths[2], 'online-hosted-topology-gate_test.py'),
            (paths[3], '--suite vector-topology-persistence'), (paths[4], 'triggered_by'), (paths[7], 'browserAPIFromResponse('),
            (paths[5], 'validate_features'), (paths[5], 'SNAP_EXPECTED'), (paths[5], 'verify_snap'), (paths[5], 'archive_physical_evidence'), (paths[7], 'graph, preview'), (paths[4], 'snap_geometry'), (paths[4], 'check_polygon_overlap'), (paths[4], 'check_polygon_gap'), (paths[4], 'check_line_self_overlap'), (paths[4], 'line_self_overlap_expected'), (paths[4], 'line_self_overlap_input'), (paths[4], 'check_line_self_intersection'), (paths[4], 'line_self_intersection_expected'), (paths[4], 'line_self_intersection_input'), (paths[4], 'split_line_intersections'), (paths[4], "'scope': 'all'"), (paths[4], 'split_line_scope'), (paths[5], '多次到访'), (paths[5], '切点原重'), (paths[7], "expect(evidence.split_line_scope).toBe('all')"), (paths[7], "split_lines: ['LineString', 43]"), (paths[7], 'fullPageRead'), (paths[7], ".table-preview .el-pagination__sizes .el-select"), (paths[4], 'split_line_expected'), (paths[4], 'split_line_input'), (paths[4], 'group_line_components'), (paths[4], 'line_component_input'), (paths[4], 'line_component_expected'), (paths[5], 'verify_line_component'), (paths[5], 'line_component_expected_features'), (paths[5], 'line-component-input.gpkg'), (paths[5], 'line-components.gpkg'), (paths[7], 'line_component_expected'), (paths[7], '[evidence.sources[13].id]'), (paths[5], 'component_id'), (paths[4], 'merge_line_chains'), (paths[4], 'line_chain_input'), (paths[5], 'verify_line_chain'), (paths[5], 'line-chain-input.gpkg'), (paths[7], 'line_chain_expected'), (paths[7], 'line_chain_members_expected'), (paths[7], '[evidence.sources[14].id]'), (paths[5], 'source_part_no'), (paths[5], 'is_reversed'), (paths[7], 'expectedOriginalLines'), (paths[7], 'Object.keys(partExpected[0].properties)'), (paths[7], 'Object.fromEntries(fields.map(name => [name,feature.get(name)]))'), (paths[7], 'expectedOutputGeometry'), (paths[7], 'expectedGeometryTypes(output.port)'), (paths[7], 'expectedTypes.length'), (paths[7], '.toEqual(expectedTypes)'), (paths[5], 'verify_split_line'), (paths[5], 'split_line_expected_features'), (paths[5], 'split-line-input.gpkg'), (paths[5], 'split-lines.gpkg'), (paths[7], 'split_line_expected'), (paths[7], '[evidence.sources[12].id]'), (paths[5], 'part_no'), (paths[5], 'segment_no'), (paths[4], 'check_line_intersection'), (paths[4], 'line_intersection_expected'), (paths[4], 'line_intersection_input'), (paths[5], 'verify_line_self_overlap'), (paths[5], 'line_self_overlap_expected_features'), (paths[5], 'line-self-overlap-input.gpkg'), (paths[5], 'line-self-overlaps.gpkg'), (paths[5], 'verify_line_self_intersection'), (paths[5], 'line_self_intersection_expected_features'), (paths[5], 'line-self-intersection-input.gpkg'), (paths[5], 'line-self-intersections.gpkg'), (paths[5], 'verify_line_intersection'), (paths[5], 'line_intersection_expected_features'), (paths[5], 'line-intersection-input.gpkg'), (paths[5], 'line-intersections.gpkg'), (paths[7], 'line_self_overlap_expected'), (paths[7], '[evidence.sources[9].id]'), (paths[7], 'line_self_intersection_expected'), (paths[7], '[evidence.sources[11].id]'), (paths[7], 'line_intersection_expected'), (paths[7], '[evidence.sources[10].id]'), (paths[4], 'check_line_overlap'), (paths[4], 'line_overlap_expected'), (paths[4], 'line_overlap_input'), (paths[5], 'verify_line_overlap'), (paths[5], 'line_overlap_expected_features'), (paths[5], 'line-overlap-input.gpkg'), (paths[5], 'line-overlaps.gpkg'), (paths[7], 'line_overlap_expected'), (paths[7], 'overlap_length'), (paths[7], '[evidence.sources[8].id]'), (paths[4], 'check_dangling_points'), (paths[4], 'dangling_expected'), (paths[4], 'dangling_input'), (paths[5], 'verify_dangling'), (paths[5], 'dangling_expected_features'), (paths[5], 'dangling-input.gpkg'), (paths[5], 'dangling.gpkg'), (paths[7], 'dangling_expected'), (paths[7], "source_id:feature.get('source_id')"), (paths[7], "geometry.type).toBe('Point')"), (paths[7], '[evidence.sources[7].id]'), (paths[4], 'gap_coverage'), (paths[5], 'verify_gap'), (paths[5], 'gap_expected_features'), (paths[5], 'gap-input.gpkg'), (paths[5], 'gap-coverage.gpkg'), (paths[5], 'gaps.gpkg'), (paths[7], 'gap_expected'), (paths[7], 'gapRings'), (paths[7], 'gap_area'), (paths[7], '[evidence.sources[5].id, evidence.sources[6].id]'), (paths[4], 'post_browser_physical'), (paths[5], 'verify_overlap'), (paths[5], 'overlap_expected_features'), (paths[7], 'overlap_expected'), (paths[7], 'rendered'), (paths[4], 'validate_failed_snap'), (paths[4], 'collapsed_snap_diagnostic'), (paths[4], 'topology-snap-failure.json'), (paths[4], 'scan_ids(client)'), (paths[7], 'decodePreviewEWKB'), (paths[7], 'snapCoordinates'), (paths[7], 'failed_execution_id'), (paths[5], 'validate_repaired'), (paths[4], 'repair_geometry'), (paths[7], 'row.after_valid'), (paths[7], 'topology-source-lineage-raw.json'), (paths[6], 'root_squash'), (paths[7], 'getImageData'),
            (paths[7], 'toEqual(snapCoordinates.map(line => line.map(webMercatorPreviewCoordinate))'),
            (paths[7], "getProjection().getCode() !== 'EPSG:3857'"), (paths[12], 'webMercatorPreviewCoordinate'),
            (paths[11], 'same-CRS display coordinates exactly'), (paths[12], 'return [x, y]'),
            (paths[8], 'case "vector-topology-persistence":'), (paths[9], 'test_hosted_topology_physical_oracle'), (paths[9], 'test_hosted_line_component_fixture_rejects_real_physical_corruption'), (paths[0], 'ADDP_ONLINE_TOPOLOGY_CASE: ${{ inputs.topology_case }}'),
            (paths[3], 'full|line-network-normalize'), (paths[4], 'run_normalize_scenario'),
            (paths[5], 'normalize_worker'), (paths[7], 'normalizedMapExpectation'),
            (paths[13], 'test_real_playwright_discovery_selects_exactly_one_case_without_running_business'),
            (paths[13], "[*args,'--list','--reporter=json']"),
            (paths[0], '          - line-network-normalize-chains'), (paths[3], 'full|line-network-normalize|line-network-normalize-chains'),
            (paths[5], 'composition_expected_features'), (paths[5], 'verify_composition_relations'),
            (paths[4], "'depends_on':['normal','chains'] if composition and port=='edge_sources' else ['chains'] if composition else ['normal']"), (paths[4], 'invalid_chain_id_field'),
            (paths[7], 'if(expected.length>20)'), (paths[7], 'chains:9,chain_edges:15,edge_sources:22'),
            (paths[9], 'test_hosted_normalize_chains_case_three_save_independent_physical_oracle'),
            (paths[15], 'test_extension_case_is_bound_without_old_business_or_capacity'),
            (paths[0], '          - geometry-difference'), (paths[3], 'geometry-difference|polygon-dissolve'),
            (paths[5], 'DIFFERENCE_FAILURES'), (paths[5], 'def difference_features('), (paths[5], 'def verify_difference('), (paths[5], 'def difference_worker('), (paths[5], 'def mixed_overlay_worker('), (paths[5], 'def verify_mixed_overlay('),
            (paths[4], 'def difference_definition('), (paths[4], 'def run_difference_scenario('), (paths[4], 'def validate_difference_failure('), (paths[4], 'def validate_difference_browser_raw('), (paths[4], 'def run_mixed_overlay_scenario('), (paths[4], 'def validate_frozen_diagnostic_clipboards('),
            (paths[7], '几何差集独立普通User双源混合成果及四失败保护'), (paths[7], 'async function verifyDifferenceCase('), (paths[7], 'async function verifyMixedOverlayCase('), (paths[7], 'topology-difference-browser-raw.json'),
            (paths[9], 'test_difference_t4_mixed_mask_and_four_refusals_independent_ogr'), (paths[13], 'class DifferenceOnlineTest'), (paths[13], 'class DifferenceBrowserRawTest'), (paths[13], 'test_difference_requires_resource_visibility_before_any_execution'),
            (paths[15], 'test_difference_case_is_bound_without_old_business_or_capacity'), (paths[16], 'class DifferenceFixtureTest'),
            (paths[0], '          - polygon-dissolve'), (paths[3], 'polygon-dissolve|intersection-overlay'),
            (paths[5], 'DISSOLVE_FAILURES'), (paths[5], 'def dissolve_features('), (paths[5], 'def verify_dissolve('), (paths[5], 'def dissolve_worker('),
            (paths[4], 'def dissolve_definition('), (paths[4], 'def run_dissolve_scenario('), (paths[4], 'def validate_dissolve_failure('), (paths[4], 'def validate_dissolve_browser_raw('),
            (paths[4], 'dissolve requires complete authorized source lineage before execution'), (paths[4], 'topology-dissolve-checkpoint.json'),
            (paths[7], '融合几何独立普通User分组全局双成果及八失败保护'), (paths[7], 'async function verifyDissolveCase('), (paths[7], 'async function assertDissolveMap('), (paths[7], 'topology-dissolve-browser-raw.json'),
            (paths[9], 'test_dissolve_t4_two_success_eight_refusals_four_saves_and_ogr'),
            (paths[13], 'class DissolveOnlineTest'), (paths[13], 'class DissolveBrowserRawTest'), (paths[13], 'test_dissolve_requires_resource_visibility_before_any_execution'),
            (paths[15], 'test_dissolve_case_is_bound_without_old_business_or_capacity'), (paths[16], 'class DissolveFixtureTest'),
            (paths[0], '          - intersection-overlay'), (paths[3], 'intersection-overlay|line-nodes'),
            (paths[5], 'def overlay_features('), (paths[5], 'def verify_overlay('), (paths[5], 'def overlay_worker('), (paths[5], 'def overlay_geometry('),
            (paths[4], 'def run_overlay_scenario('), (paths[4], 'return run_prepared_file_scenario(repository,env,client,physical_runner,browser_runner,fixture.OVERLAY_CASE)'), (paths[4], 'def validate_overlay_browser_raw('),
            (paths[4], 'mixed overlay requires complete authorized source lineage before execution'), (paths[4], 'topology-overlay-checkpoint.json'),
            (paths[7], 'async function verifyOverlayCase('), (paths[7], 'async function assertOverlayCollectionPixels('), (paths[7], 'topology-overlay-browser-raw.json'),
            (paths[12], 'export function webMercatorPreviewGeometry('),
            (paths[9], 'test_intersection_overlay_t4_fixture_full_mixed_and_four_refusals'),
            (paths[13], 'class OverlayOnlineTest'), (paths[13], 'class OverlayBrowserRawTest'), (paths[13], 'class OverlayBrowserContractTest'),
            (paths[13], 'test_overlay_requires_formal_resource_visibility_before_any_business_execution'),
            (paths[15], 'test_overlay_case_is_bound_without_old_business_or_capacity'), (paths[16], 'class OverlayFixtureTest'),
            (paths[0], '          - line-nodes'), (paths[3], 'line-nodes|line-trimming|full'),
            (paths[5], 'def nodes_features('), (paths[5], 'def verify_nodes('), (paths[5], 'def nodes_worker('),
            (paths[4], 'def nodes_definition('), (paths[4], 'def validate_nodes_failure('), (paths[4], 'def validate_nodes_browser_raw('),
            (paths[7], 'topology-nodes-browser-raw.json'), (paths[7], 'function assertNodesLineage('),
            (paths[9], 'test_hosted_line_nodes_dual_point_nine_failures_and_independent_oracle'),
            (paths[13], 'class NodesOnlineTest'), (paths[15], 'test_nodes_case_is_bound_without_old_business_or_capacity'), (paths[16], 'class NodesFixtureTest'),
            (paths[0], '          - line-trimming'), (paths[3], 'line-trimming|full|line-network-normalize'),
            (paths[5], 'def trim_features('), (paths[5], 'def trim_worker('), (paths[4], 'def trim_definition('),
            (paths[4], 'def validate_trim_failure('), (paths[4], 'def validate_trim_browser_raw('), (paths[7], 'assertTrimRemovedSegment'),
            (paths[7], 'topology-trim-browser-raw.json'), (paths[7], 'record.monitor_page.execution.error_details'),
            (paths[9], 'test_hosted_line_trim_case_dual_save_eight_failures_and_independent_oracle'),
            (paths[13], 'class TrimOnlineTest'), (paths[15], 'test_trim_case_is_bound_without_old_business_or_capacity'),
            (paths[0], '          - line-extension'), (paths[3], 'line-proximity|line-extension'),
            (paths[0], '          - polygon-rings-input-diagnostics'), (paths[3], 'polygon-rings|polygon-rings-input-diagnostics'),
            (paths[5], 'def rings_diagnostic_worker('), (paths[4], 'RINGS_DIAGNOSTIC_SPECS'), (paths[9], 'test_hosted_polygon_ring_diagnostics_only_two_real_file_rejections'), (paths[13], 'class RingInputDiagnosticOnlineTest'),
            (paths[0], '          - vertex-extraction'), (paths[3], 'vertex-extraction|geometry-difference'),
            (paths[5], 'def vertices_features('), (paths[5], 'def verify_vertices('), (paths[5], 'def vertices_worker('), (paths[5], 'VERTICES_FAILURES'),
            (paths[4], 'def vertices_definition('), (paths[4], 'def run_vertices_scenario('), (paths[4], 'def validate_vertices_browser_raw('), (paths[4], 'vertices require complete formally authorized source lineage before execution'),
            (paths[7], '顶点提取独立普通User三Point成果及七失败保护'), (paths[7], 'async function verifyVerticesCase('), (paths[7], 'topology-vertices-browser-raw.json'), (paths[7], 'if(vertices)observation.preview_text=await previewResponse.text()'),
            (paths[9], 'test_vertex_extraction_t4_three_saves_seven_refusals_and_independent_ogr'),
            (paths[13], 'class VerticesOnlineTest'), (paths[13], 'test_vertices_formal_resource_visibility_precedes_any_business_execution'),
            (paths[15], 'test_vertices_case_is_bound_without_old_business_or_capacity'), (paths[16], 'class VerticesFixtureTest'),
            (paths[0], '          - polygon-rings'), (paths[3], 'endpoint-snapping|polygon-rings'),
            (paths[5], 'def verify_rings('), (paths[4], 'def run_rings_scenario('), (paths[4], 'validate_rings_preview_text'),
            (paths[7], 'topology-rings-browser-raw.json'), (paths[7], 'raw.preview_text=await previewResponse.text()'),
            (paths[13], 'class RingsOnlineTest'),
            (paths[0], '          - endpoint-snapping'), (paths[3], 'line-extension|endpoint-snapping'),
            (paths[5], 'def endpoint_features('), (paths[5], 'def verify_endpoint('), (paths[4], 'def endpoint_definition('),
            (paths[7], 'topology-endpoint-browser-raw.json'), (paths[7], 'setCenter([24.25,4])'),
            (paths[9], 'test_hosted_endpoint_case_dual_save_four_real_failures_and_independent_oracle'),
            (paths[13], 'class EndpointOnlineTest'), (paths[15], 'test_endpoint_case_is_bound_without_old_business_or_capacity'),
            (paths[5], 'def verify_extension('), (paths[4], 'def validate_extension_graph('),
            (paths[7], 'assertExtensionLineMap'), (paths[7], 'new_segment_pixels'),
            (paths[7], 'topology-extension-browser-raw.json'), (paths[4], "prefix='endpoint' if endpoint else 'extension'"),
            (paths[9], 'test_hosted_line_extension_case_dual_save_failure_barrier_and_independent_oracle'),
            (paths[0], '          - line-proximity'), (paths[3], 'operator-input-diagnostics|line-proximity'),
            (paths[5], 'def verify_proximity('), (paths[4], 'def validate_proximity_graph('),
            (paths[7], 'assertProximityPointMap'), (paths[7], 'topology-proximity-browser-raw.json'),
            (paths[9], 'test_hosted_line_proximity_case_exact_seven_points_and_independent_oracle'),
            (paths[0], '          - operator-input-diagnostics'), (paths[3], 'multi-distance-buffer|operator-input-diagnostics'),
            (paths[5], 'def diagnostic_worker('), (paths[4], 'def validate_input_failure('),
            (paths[9], 'test_hosted_input_diagnostic_sources_reach_exact_typed_failure_without_save'),
            (paths[4], 'sixteen same-UUID observations'), (paths[7], 'assertInputDiagnosticPanel'),
            (paths[7], 'await page.reload()'), (paths[7], 'observations).toHaveLength(keys.length * owners.length * locales.length)'),
            (paths[0], '          - multi-distance-buffer'), (paths[3], 'line-network-normalize-chains|multi-distance-buffer'),
            (paths[5], 'def buffer_worker('), (paths[5], 'def verify_buffer('),
            (paths[4], "'operator':'batch_buffer'"), (paths[4], "cause='distance_conflict'"),
            (paths[7], '多距缓冲独立普通User单成果与重名拒绝'),
            (paths[9], 'test_hosted_buffer_case_real_save_and_independent_oracle'),
            (paths[14], 'frontend-directory: console/frontend'), (paths[14], 'frontend-directory: manager/frontend')
        )):
            target = self.repository / relative; original = target.read_text(); target.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_topology_profile(self.repository, registered)
            target.write_text(original)

        # Each selected case must install and await the shared observer itself.
        target=self.repository/paths[7];original=target.read_text()
        for title in ('线端延伸独立普通User双成果与精确首次交点拒绝','端点吸附独立普通User线与Point双成果及四失败保护'):
            marker="test('"+title+"'";offset=original.index(marker);prefix,body=original[:offset],original[offset:]
            changed=body.replace('  await observeLineageCanvas(page)\n','',1)
            for altered in (changed,changed.replace('  await verifyLineEditCase(page,evidence,directory)\n','  await verifyLineEditCase(page,evidence,directory)\n  await observeLineageCanvas(page)\n',1)):
                target.write_text(prefix+altered)
                with self.assertRaises(CHECK.RegistrationError):CHECK.validate_vector_topology_profile(self.repository,registered)
        target.write_text(original)

    def test_native_cleanup_requires_unique_case_route_private_topology_and_curated_reports(self):
        source = SCRIPT.parents[2]
        paths = ('scripts/test/online-hosted-cleanup-native-gate.sh', 'scripts/test/cleanup-native-infra.py',
                 'scripts/test/online-gate.py', 'scripts/test/online-preflight.py',
                 'scripts/test/cleanup-native-effects-online.py', 'scripts/test/native-effect-proxy.py',
                 'scripts/test/docker-compose.cleanup-native-t4.yml', 'Makefile', '.github/workflows/online-t4-gates.yml',
                 'scripts/test/execution-online-contract.json', 'business/scripts/online-manager-minio-fixture.sh')
        for relative in paths:
            target = self.repository / relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        CHECK.validate_native_cleanup_profile(self.repository, {'cleanup-native-effects'})
        lifecycle = self.repository / 'scripts/test/online-hosted-cleanup-native-gate.sh'
        original_lifecycle = lifecycle.read_text()
        lifecycle.write_text(original_lifecycle.replace('--jobs 1', '--jobs 2'))
        with self.assertRaises(CHECK.RegistrationError):
            CHECK.validate_native_cleanup_profile(self.repository, {'cleanup-native-effects'})
        lifecycle.write_text(original_lifecycle)
        mutations = ((paths[0], 'cleanup-native-infra.py prepare'),
                     (paths[10], 'manager-late-writer'),
                     (paths[0], 'export MANAGER_EXECUTION_LEASE_DURATION=30s MANAGER_EXECUTION_HEARTBEAT_INTERVAL=5s'), (paths[0], 'model3d-workflow-engine'),
                     (paths[1], 'internal://cleanup-native-dlq-proxy:29092'), (paths[2], "contract['native_case_checks']"),
                     (paths[6], 'cleanup-native-object-proxy:19000'), (paths[7], 'scripts/test/cleanup-native-infra_test.py'),
                     (paths[8], "inputs.suite != 'cleanup-native-effects'"), (paths[8], '/cleanup-native-effects.json'))
        for relative, fragment in self.contract_mutations(mutations):
            path = self.repository / relative; original = path.read_text(); path.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_native_cleanup_profile(self.repository, {'cleanup-native-effects'})
            path.write_text(original)

    def test_execution_profiles_require_reports_recovery_and_exact_owners(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'Makefile', 'scripts/test/online-gate.py',
                 'scripts/test/online-gate_test.py', 'scripts/test/online-preflight.py',
                 'scripts/test/online-hosted-security-gate.sh', 'scripts/test/online-hosted-security-gate_test.py',
                 'scripts/test/docker-compose.graph-protection-t4.yml', 'scripts/test/docker-compose.cleanup-execution-t4.yml',
                 'console/frontend/e2e/online/cleanup-execution.spec.js')
        for relative in paths:
            target = self.repository / relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        CHECK.validate_execution_profiles(self.repository, {'graph-protection', 'cleanup-execution'})
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite != 'cleanup-execution'"), (paths[0], '- execution-lifecycle'), (paths[0], 'Upload Hosted execution evidence'),
                                   (paths[0], '/execution-recovery.txt'),
                                   (paths[2], 'validate_execution_archive(profile, suite_report'), (paths[2], 'running_process_crash_without_replay'),
                                   (paths[4], 'independent runtime instance identities'), (paths[5], 'python3 -m scripts.test.execution-online-support resume'),
                                   (paths[6], 'test_execution_recovery_scenario_and_residual_failures_still_destroy_and_fail'),
                                   (paths[7], '127.0.0.1:18186:8186'), (paths[7], 'ports: !override'), (paths[7], 'restart: "no"'), (paths[8], '  asset-backend:'))):
            file = self.repository / relative; original = file.read_text()
            with self.subTest(fragment=fragment):
                if fragment == 'restart: "no"':
                    before, peer = original.split('  graph-backend-peer:', 1)
                    changed = before + '  graph-backend-peer:' + peer.replace(fragment, '', 1)
                else:
                    changed = original.replace(fragment, '', 1)
                file.write_text(changed)
                with self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_execution_profiles(self.repository, {'graph-protection', 'cleanup-execution'})
                file.write_text(original)

    def test_graph_protection_requires_synthetic_lifecycle_and_regressions(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'Makefile',
                 'scripts/test/online-hosted-security-gate.sh', 'scripts/test/graph-protection-online.py',
                 'business/scripts/online-graph-fixture.py', 'business/docker-compose.online-graph.yml',
                 'console/frontend/e2e/online/graph-protection.spec.js',
                 'console/frontend/e2e/online/develop-graph-query.spec.js',
                 'scripts/test/docker-compose.graph-protection-t4.yml', 'graph/frontend/Dockerfile', 'graph/frontend/nginx.conf',
                 'scripts/test/graph-review-online.py', 'scripts/test/graph-review-extractor.py', 'console/frontend/e2e/online/graph-review.spec.js',
                 'scripts/test/online-gate.py', 'scripts/utils/hosted-online.sh', 'console/frontend/e2e/graph-visual.fixture.js', 'console/frontend/e2e/graph-relationship.fixture.js')
        for relative in paths:
            target = self.repository / relative; target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, target)
        CHECK.validate_graph_protection_profile(self.repository, {'graph-protection'})
        for relative, fragment in self.contract_mutations(((paths[0], 'ADDP_ONLINE_GRAPH_CASE: ${{ inputs.graph_case }}'), (paths[0], '- endpoint-geometry'), (paths[0], '- endpoint-same-color'), (paths[2], 'full|endpoint-geometry|endpoint-same-color|execution-lifecycle)'), (paths[3], 'verify_same_color_geometry'), (paths[17], 'graphOverlapPaint'), (paths[3], 'verify_endpoint_geometry'), (paths[3], 'run_endpoint_case'), (paths[17], 'node_geometry'), (paths[16], 'graphEndpointGeometry'), (paths[16], 'stableExposedGraphPixels'), (paths[16], 'page.mouse.down'), (paths[0], "inputs.suite != 'graph-protection'"),
                                   (paths[1], 'graph-protection-online_test.py'), (paths[1], 'graph-review-online_test.py'),
                                   (paths[1], 'console/frontend/e2e/online/graph-review.spec.js'),
                                   (paths[2], 'develop,graph,manager,service,transfer'),
                                   (paths[3], 'same_engine_control'), (paths[3], 'separate_engine_control'),
                                   (paths[2], ',console,graph-frontend,develop-frontend,service-frontend,nginx'),
                                   (paths[3], 'report["service_graph_unmanaged"] = run_service_graph_phase('),
                                   (paths[3], 'report["service_graph_protected"] = run_service_graph_phase('),
                                   (paths[3], 'verify_service_graph_denial'),
                                   (paths[3], 'verify_service_graph_foreign'),
                                   (paths[3], 'len(foreign_checks) == 4'),
                                   (paths[3], '"cross_tenant_runtime_verified": True'),
                                   (paths[3], 'ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_TENANT_ID'),
                                   (paths[6], 'api.post(definition.endpoints.execute'),
                                   (paths[6], 'public_https_verified: false'),
                                   (paths[0], '- neo4j'), (paths[0], 'ADDP_ONLINE_GRAPH_ENGINE: ${{ inputs.graph_engine }}'),
                                   (paths[0], "group: online-t4-${{ inputs.suite }}${{ inputs.suite == 'graph-protection' && format('-{0}', inputs.graph_engine) || '' }}"),
                                   (paths[0], "cancel-in-progress: false"),
                                   (paths[2], 'graph-control.json'), (paths[2], 'graph-review.json'), (paths[3], 'run_review'),
                                   ('scripts/test/graph-review-online.py', 'cross_graph_404=True'),
                                   ('console/frontend/e2e/online/graph-review.spec.js', 'batch_status: 500'), (paths[5], 'ports: !reset []'), (paths[4], '--volumes'), (paths[5], 'tmpfs:'),
                                   (paths[6], 'public_switch_disabled: true'), (paths[3], 'report["browser"] = run_browser('),
                                   (paths[2], 'playwright install --with-deps chromium'),
                                   (paths[1], 'console/frontend/e2e/online/graph-protection.spec.js'),
                                   (paths[3], 'report["develop_unmanaged"] = run_develop_browser('),
                                   (paths[3], 'report["develop_protected"] = run_develop_browser('),
                                   (paths[7], 'typed_parameters: true'), (paths[7], 'protected_result_absent: true'),
                                   (paths[8], '127.0.0.1:8180:8180'), (paths[9], 'COPY graph/frontend/nginx.conf'),
                                   (paths[10], 'try_files $uri $uri/ /index.html;'), (paths[6], 'theme_canvas_pixels: true'),
                                   (paths[6], 'graph-browser-diagnostics.json'), (paths[6], 'graphBrowserDiagnostic('),
                                   (paths[6], 'addp.graph-protection-browser/v7'), (paths[6], 'theme_typography: true'),
                                   (paths[6], 'graphDocumentHasThemeTypography)'),
                                   (paths[6], 'search_stable_visible: true'), (paths[6], 'expansion_stable_visible: true'), (paths[6], 'layout_stable_visible: true'), (paths[6], 'graphNodeHits('),
                                   (paths[13], 'selection_stable_visible: true'), (paths[13], 'stableEmptyReviewSelection)'),
                                   (paths[3], 'addp.graph-protection-online/v16'), (paths[3], 'verify_relationships'), (paths[3], 'verify_dense_filters'), (paths[3], 'verify_node_filters'), (paths[3], 'graph-node-filter-frame.json'), (paths[6], 'graph-node-filter-frame.json'), (paths[3], 'graph-relationship-filter-frame.json'), (paths[3], 'graph-relationship-hit-frame.json'), (paths[17], 'page.mouse.click'), (paths[6], 'installGraphRelationshipPaint'), (paths[6], 'graph-relationship-filter-frame.json'), (paths[3], 'relationship_pixels'), (paths[16], 'stableGraphColorPixels'), (paths[3], 'verify_dense'), (paths[3], 'run_dense'), (paths[3], 'graph-dense-stable-frame.json'), (paths[4], 'def exploration('), (paths[16], 'denseGraphStages'), (paths[3], 'verify_search_frame'), (paths[3], 'verify_exploration'), (paths[3], 'verify_native_edges'), (paths[3], 'native_path_edges(reader, target, ids)'), (paths[6], 'nativeNodes, expected.native_edges,'), (paths[3], 'verify_pixel_frame'), (paths[11], 'verify_selection'),
                                   (paths[16], 'fillPixelCount'), (paths[6], 'count: found.nodes.length, color, fillColor'), (paths[16], 'getImageData'), (paths[16], 'exploreGraphLayouts'), (paths[16], 'clickGraphNode'), (paths[16], 'getAnimations'),
                                   (paths[8], '127.0.0.1:8186:8186'),
                                   (paths[2], 'GRAPH_URL=http://127.0.0.1:8186'),
                                   (paths[1], 'console/frontend/e2e/online/develop-graph-query.spec.js'))):
            target = self.repository / relative; original = target.read_text()
            target.write_text(original.replace(fragment, 'removed'))
            with self.subTest(fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_graph_protection_profile(self.repository, {'graph-protection'})
            target.write_text(original)

        overlay = self.repository / paths[8]
        original = overlay.read_text()
        for binding in ('0.0.0.0:8186:8186', '127.0.0.1:8187:8186', '127.0.0.1:8186:8187',
                        '127.0.0.1:8186:8186", "0.0.0.0:18186:8186'):
            overlay.write_text(original.replace('127.0.0.1:8186:8186', binding))
            with self.subTest(binding=binding), self.assertRaisesRegex(CHECK.RegistrationError, 'GRAPH_URL'):
                CHECK.validate_graph_protection_profile(self.repository, {'graph-protection'})
        for owner, variable in CHECK.load_suite_registry(self.repository)['graph-protection'].services:
            service = 'gateway' if owner == 'gateway' else owner + '-backend'
            block = CHECK.compose_service_block(original, service)
            overlay.write_text(original.replace(block, ''))
            with self.subTest(missing=service), self.assertRaisesRegex(CHECK.RegistrationError, variable):
                CHECK.validate_graph_protection_profile(self.repository, {'graph-protection'})
        overlay.write_text(original)

    def test_online_aggregate_follows_focused_security_owner(self):
        makefile = "test-online-runner:\n\t@$(MAKE) test-security-online-runner\n\ntest-security-online-runner:\n\t@python3 -m unittest security_fixture_test.py\n"
        self.assertIn("security_fixture_test.py", CHECK.make_target_commands(makefile, "test-online-runner"))
        self.assertNotIn("security_fixture_test.py", CHECK.make_target_commands(makefile.replace("test-security-online-runner", "@true"), "test-online-runner"))

    def test_pg_authorization_requires_isolated_manual_profile(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py',
                 'scripts/test/online-hosted-pg-authorization-gate.sh',
                 'scripts/test/pg-source-authorization-online.py', 'Makefile',
                 'console/frontend/e2e/online/pg-source-authorization.spec.js',
                 'business/scripts/online-metric-postgres-fixture.sh')
        for relative in paths:
            destination = self.repository / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, destination)
        CHECK.validate_pg_authorization_profile(self.repository, {'pg-source-authorization'})
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite != 'pg-source-authorization'"),
                                   (paths[0], 'name: Validate requested PG source commit'),
                                   (paths[0], 'ref: ${{ inputs.pg_source_commit || github.sha }}'),
                                   (paths[0], 'git merge-base --is-ancestor "$selected" "$PG_DISPATCH_COMMIT"'),
                                   (paths[0], "if: inputs.pg_cpu_comparison"),
                                   (paths[0], "ADDP_ONLINE_PG_CPU_ARM: '3'"),
                                   (paths[0], '${{ runner.temp }}/addp-pg-cpu3-${{ github.run_id }}/logs/'),
                                   (paths[2], 'online-metric-postgres-fixture.sh stop'),
                                   (paths[3], 'lifecycle.cleanup()'),
                                   (paths[4], 'test-pg-authorization-online-runner'),
                                   (paths[2], 'playwright install --with-deps chromium'),
                                   (paths[3], 'browser.finish()'), (paths[5], 'same_iframe_without_relogin'),
                                   (paths[3], 'self.meta_recovery_flow('), (paths[3], "with DependencyOutage('meta')"),
                                   (paths[3], 'lifecycle.catalog_flow('),
                                   (paths[2], 'for start_target in -meta -security -transfer -manager -catalog -system'),
                                   (paths[2], 'export SECURITY_URL='),
                                   (paths[2], 'export TRANSFER_SERVICE_CLIENT_SECRET='),
                                   (paths[2], 'export META_SERVICE_CLIENT_SECRET='),
                                   (paths[3], 'lifecycle.production_flow('),
                                   (paths[2], 'for start_target in -system -gateway'),
                                   (paths[2], '--exact-process "$start_target"'),
                                   (paths[2], 'export ADDP_ONLINE_PG_SOURCE_PREFIX='), (paths[2], 'PGAPPNAME='),
                                   (paths[3], "environment['PGAPPNAME'] = source_application_name(self.module)"),
                                   (paths[3], 'def source_connection_summary('),
                                   (paths[3], "evidence['connection_observation'] = barrier.connection_observation("),
                                   (paths[6], 'log_directory=pg_source_private'), (paths[6], 'log_destination=jsonlog'),
                                   (paths[6], 'ALTER ROLE metric_reader SET log_min_duration_statement = 0;'),
                                   (paths[3], 'lifecycle.workspace_flow('),
                                   (paths[5], 'browser_revocation_denies_manager_read'),
                                   (paths[5], 'integrated_create_picker_without_write'),
                                   (paths[3], "with DependencyOutage('catalog')"),
                                   (paths[3], 'catalog_offline_explicit_direct_grant_and_revocation'),
                                   (paths[3], 'catalog_recovery_preserves_original_rules'),
                                   (paths[3], 'self.content_change_flow('),
                                   (paths[3], 'existing_grant_reads_reset_content'),
                                   (paths[6], 'LOCK TABLE public.metric_people'),
                                   (paths[6], 'pg-content:baseline'),
                                   (paths[2], 'export CATALOG_SERVICE_CLIENT_SECRET='))):
            path = self.repository / relative
            original = path.read_text()
            self.assertIn(fragment, original, 'PG profile mutation must remove an existing requirement')
            path.write_text(original.replace(fragment, 'removed'))
            with self.subTest(relative=relative), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_pg_authorization_profile(self.repository, {'pg-source-authorization'})
            path.write_text(original)

    def test_capacity_requires_full_scene_resource_profile_and_owner_regressions(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py',
                 'scripts/test/online-hosted-raster-capacity-gate.sh', 'scripts/utils/hosted-product-runtime.sh',
                 'scripts/test/raster-workflow-capacity-online.py', 'business/scripts/online-raster-capacity-fixture.py', 'Makefile', 'scripts/test/raster-workflow-online.py',
                 'system/backend/cmd/online-test-fixture/main.go', 'engines/geopython-workflow/test_online_raster_fixture.py', 'scripts/utils/capacity_resources.py', 'scripts/test/online-engine-registration.py',
                 'scripts/test/raster-workflow-capacity-online_test.py', 'scripts/test/common-postgres-gate.sh')
        for relative in paths:
            destination = self.repository / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, destination)
        registered = {'raster-workflow-capacity'}
        CHECK.validate_raster_capacity_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "inputs.suite == 'raster-workflow-capacity'"),
                (paths[2], '--cpus 4 --memory 2g --memory-swap 2g'),
                (paths[2], 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'),
                (paths[3], 'Runtime default entry mismatch'), (paths[4], 'strict_sizes(artifact,actual,item)'),
                (paths[4], 'CACHE_VALUES=(64,128,256)'), (paths[5], 'public asset checksum changed'),
                (paths[5], 'full_check=True'), (paths[6], 'scripts/test/online-raster-capacity-fixture_test.py'),
                (paths[7], 'type(value) is not int'), (paths[7], 'len(set(sizes)) != 1'),
                (paths[7], 'size_evidence'), (paths[4], 'def run_directories('),
                (paths[4], 'automatic_scans=28'), (paths[5], 'def verify_mosaic_directory('),
                (paths[8], 'case "raster-workflow-capacity":'),
                (paths[9], 'test_capacity_directory_oracle_rejects_corrupt_components_and_scope'),
                (paths[4], 'from scripts.utils import capacity_resources'),
                (paths[4], 'capacity_resources.cgroup_directory'),
                (paths[4], 'capacity_resources.read_metrics'),
                (paths[10], 'memory.peak'), (paths[10], 'oom_kill'),
                (paths[10], 'memory.swap.max'), (paths[10], 'quota/period!=4'),
                (paths[10], 'maximum!=2*(1<<30)'),
                (paths[4], 'class CapacityMetadataGrants:'),
                (paths[4], 'authorization.cleanup()'), (paths[4], 'def verify_basic_rescans('),
                (paths[4], 's.parent_execution_id=e.execution_id'),
                (paths[4], 'class SnapshotQueryError('), (paths[4], 'capacity-snapshots.json'),
                (paths[12], 'test_sqlstate_response_shapes_and_sensitive_output_are_classified'),
                (paths[12], 'test_execution_query_runs_on_real_postgres'),
                (paths[13], 'online-capacity-snapshots'),
                (paths[11], 'remaining <= 10800'),
                (paths[11], 'def metadata_facts_evidence('), (paths[11], 'basis_not_complete'),
                (paths[4], 'on_evidence=self.capture_facts'), (paths[4], 'capacity-failure.json'),
                (paths[12], 'test_capacity_grants_observed_multi_tiff_and_archives_authorization_facts'),
                (paths[12], 'test_cleanup_runs_for_success_scope_rejection_and_failed_business'))):
            path = self.repository / relative
            original = path.read_text()
            path.write_text(original.replace(fragment, 'removed'))
            with self.subTest(relative=relative), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_raster_capacity_profile(self.repository, registered)
            path.write_text(original)

    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory(prefix="addp-online-registration-")
        self.repository = Path(self.temporary.name)
        (self.repository / "scripts/test").mkdir(parents=True)
        (self.repository / "scripts/ci").mkdir(parents=True)
        shutil.copy2(Path(__file__), self.repository / "scripts/ci/check-online-ci-registration_test.py")
        (self.repository / ".github/workflows").mkdir(parents=True)
        (self.repository / "scripts/test/online-gate.py").write_text(
            textwrap.dedent(
                """\
                from dataclasses import dataclass
                @dataclass(frozen=True)
                class Suite:
                    command: tuple[str, ...]
                    services: tuple[tuple[str, str], ...]
                SUITES = {
                    "first-suite": Suite(("first",), (("system", "SYSTEM_URL"),)),
                    "second-suite": Suite(("second",), (("gateway", "GATEWAY_URL"),)),
                }
                """
            ),
            encoding="utf-8",
        )
        (self.repository / "scripts/test/online-host-gate.sh").write_text(
            textwrap.dedent(
                """\
                case "$ONLINE_SUITE" in
                  first-suite)
                    START_TARGET=-system
                    ;;
                  second-suite)
                    START_TARGET=-model
                    ;;
                esac
                python3 scripts/test/online-preflight.py --environment-only
                printf 'database=%s\\n' "$POSTGRES_DB"
                run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
                """
            ),
            encoding="utf-8",
        )
        self.workflow = self.repository / ".github/workflows/online-t4-gates.yml"
        self.workflow.write_text(self._workflow(), encoding="utf-8")

    def tearDown(self) -> None:
        self.temporary.cleanup()

    @staticmethod
    def _workflow() -> str:
        return textwrap.dedent(
            """\
            on:
              workflow_dispatch:
                inputs:
                  suite:
                    options:
                      - first-suite
                      - second-suite
            permissions:
              contents: read
            jobs:
              online:
                if: github.event_name == 'workflow_dispatch'
                runs-on:
                  - self-hosted
                  - macOS
                  - addp-online
                environment: addp-online
                env:
                  ADDP_ONLINE_ENV_FILE: ${{ vars.ADDP_ONLINE_ENV_FILE }}
                steps:
                  - env:
                      ADDP_ONLINE_ARTIFACT_DIR: ${{ runner.temp }}/addp-online-${{ github.run_id }}
                    run: bash scripts/test/online-host-gate.sh --check-only
                  - env:
                      ADDP_ONLINE_ARTIFACT_DIR: ${{ runner.temp }}/addp-online-${{ github.run_id }}
                    run: bash scripts/test/online-host-gate.sh
                  - uses: actions/upload-artifact@0123456789abcdef0123456789abcdef01234567
            """
        )

    def test_public_origin_requires_browser_preparation_dispatch_and_source(self) -> None:
        source = Path(__file__).resolve().parents[2]
        paths = (
            "scripts/test/online-hosted-public-origin-gate.sh", "scripts/test/compose-public-origin-online.py",
            "console/frontend/e2e/online/compose-public-origin.spec.js", "system/backend/cmd/online-test-fixture/main.go",
        )
        for relative in paths:
            destination = self.repository / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, destination)
        registered = {"compose-public-origin"}
        CHECK.validate_public_origin_browser_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations((
            (paths[0], "playwright install --with-deps chromium"),
            (paths[0], "up -d --no-deps --wait security-backend"),
            (paths[0], "protection_owners=manager,transfer"), (paths[1], "browser = run_browser()"),
            (paths[0], "online-metric-postgres-fixture.sh stop"),
            (paths[1], "browser = run_published_workbench_browser()"), (paths[2], "workbench_table_values"),
            (paths[2], "ADDP_ONLINE_PUBLIC_ORIGIN_BROWSER_REPORT"), (paths[3], 'values["ADDP_ONLINE_READ_USER_PASSWORD"]'),
            (paths[0], "up -d --no-deps --wait workbench-frontend portal-frontend"),
            (paths[1], "cross_module_session_reused"), (paths[2], "auth/mfa-verifications"),
            (paths[3], 'values["ADDP_ONLINE_PUBLIC_MFA_ALTERNATE_MEMBERSHIP_ID"]'),
        )):
            path = self.repository / relative
            original = path.read_text()
            path.write_text(original.replace(fragment, "removed"))
            with self.subTest(relative=relative), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_public_origin_browser_profile(self.repository, registered)
            path.write_text(original)
        (self.repository / paths[2]).unlink()
        with self.assertRaises(CHECK.RegistrationError):
            CHECK.validate_public_origin_browser_profile(self.repository, registered)

    def test_accepts_one_profile_and_workflow_choice_per_registered_suite(self) -> None:
        CHECK.check_registration(self.repository)

    def test_hdfs_requires_manual_java11_lifecycle_browser_and_owner_tests(self) -> None:
        source = SCRIPT.parents[2]
        paths = (
            "scripts/test/online-hosted-hdfs-gate.sh", "scripts/test/online-gate.py",
            "business/scripts/online-hdfs-spark-fixture.sh", "scripts/test/hdfs-spark-consumer-flow-online.py",
            "console/frontend/e2e/online/hdfs-spark-consumer-flow.spec.js", "Makefile",
            ".github/workflows/online-t4-gates.yml", "scripts/test/spark-online-evidence.py", "scripts/utils/hosted-online.sh", "scripts/utils/hosted-product-runtime.sh",
            'scripts/test/spark-table-consumer-online.py', 'business/scripts/online-spark-table-oracle.py',
            'console/frontend/e2e/online/spark-multicluster.spec.js',
        )
        for relative in paths:
            destination = self.repository / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, destination)
        registered = {"hdfs-spark-consumer-flow"}
        CHECK.validate_hdfs_spark_profile(self.repository, registered)
        self.assertIn(('security', 'SECURITY_URL'), CHECK.load_suite_registry(self.repository)['hdfs-spark-consumer-flow'].services)
        for relative, fragment in self.contract_mutations((
            (paths[0], 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'),
            (paths[0], '-security'), (paths[0], '--wait-protection-owners develop,manager'),
            (paths[0], 'SECURITY_URL=http://127.0.0.1:8194'),
            (paths[0], 'start_online_spark_runtime online-hdfs hdfs'),
            (paths[8], 'make build-images'), (paths[9], '${RUNTIME_REPORT}-runtime-build.txt'),
            (paths[8], '${RUNTIME_REPORT}-runtime.log'), (paths[8], 'com.addp.online-runtime'),
            (paths[2], 'refusing to delete a foreign container'),
            (paths[0], 'ADDP_ONLINE_DORIS_ENGINE_ID'), (paths[2], 'addp-hdfs-online-worker-b'),
            (paths[12], "batch('query', 'failure-isolation'"), (paths[3], 'validate_multicluster_receipt'), (paths[2], 'addp-hdfs-online-mysql'),
            (paths[3], 'TABLES.cleanup'), (paths[10], 'physical_after'), (paths[11], 'INNODB_TABLES'),
            (paths[3], 'SPARK.worker_evidence'), (paths[7], 'Finished task'), (paths[4], 'login('),
            (paths[4], "getByRole('dialog'"), (paths[4], 'Confirm and start scan'),
            (paths[4], 'postDataJSON()'), (paths[4], "scan_depth: 'basic'"), (paths[4], "trigger_type: 'manual'"),
            (paths[4], 'The selected scope has been scanned'),
            (paths[5], 'test-hdfs-online-runner'),
            (paths[6], "java-version: '11'"), (paths[6], '      - name: Verify HDFS owner runner contract'),
            (paths[6], "    if: github.event_name == 'workflow_dispatch' && inputs.suite == 'hdfs-spark-consumer-flow'\n"),
        )):
            path = self.repository / relative
            original = path.read_text()
            path.write_text(original.replace(fragment, 'removed'))
            with self.subTest(relative=relative, fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_hdfs_spark_profile(self.repository, registered)
            path.write_text(original)

        browser = self.repository / paths[4]
        original = browser.read_text()
        target = '`addp://engine/${expected.engine_id}/path/samples?type=directory`'
        selector = f'targets: [{target}]'
        for replacement in (
            "catalog_paths: ['samples']",
            selector.replace('/path/samples', '/path/other'),
            selector.replace('type=directory', 'type=file'),
            selector.replace('${expected.engine_id}', '1'),
            f'targets: [{target}, {target}]',
            f"{selector}, catalog_paths: ['samples']",
        ):
            browser.write_text(original.replace(selector, replacement))
            with self.subTest(selector=replacement), self.assertRaisesRegex(CHECK.RegistrationError, 'HDFS owner contract'):
                CHECK.validate_hdfs_spark_profile(self.repository, registered)
        browser.write_text(original)

        registry = self.repository / paths[1]
        original = registry.read_text()
        registry.write_text(original.replace('("security", "SECURITY_URL"),', ''))
        with self.assertRaisesRegex(CHECK.RegistrationError, 'Security'):
            CHECK.validate_hdfs_spark_profile(self.repository, registered)
        registry.write_text(original)

    def test_elasticsearch_spark_requires_product_container_worker_and_console_evidence(self) -> None:
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-hosted-elasticsearch-gate.sh',
                 'scripts/test/elasticsearch-consumer-flow-online.py', 'scripts/test/spark-online-evidence.py',
                 'console/frontend/e2e/online/elasticsearch-consumer-flow.spec.js', 'Makefile', 'scripts/utils/hosted-online.sh', 'scripts/utils/hosted-product-runtime.sh')
        for relative in paths:
            destination = self.repository / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, destination)
        CHECK.validate_elasticsearch_spark_profile(self.repository, {'elasticsearch-consumer-flow'})
        for relative, fragment in self.contract_mutations(((paths[6], '--network host'), (paths[1], 'start_online_spark_runtime online-elasticsearch elasticsearch'),
                                   (paths[2], 'validate_workflow_nodes'), (paths[3], 'Finished task'),
                                   (paths[4], '.workflow-final-result-json'), (paths[5], 'test-elasticsearch-online-runner'))):
            path = self.repository / relative
            original = path.read_text()
            path.write_text(original.replace(fragment, 'removed'))
            with self.subTest(relative=relative), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_elasticsearch_spark_profile(self.repository, {'elasticsearch-consumer-flow'})
            path.write_text(original)

    def test_hosted_setup_node_pin_matches_platform_ci(self) -> None:
        repository = SCRIPT.parents[2]
        online = (
            repository / ".github/workflows/online-t4-gates.yml"
        ).read_text(encoding="utf-8")
        platform = (
            repository / ".github/workflows/platform-ci.yml"
        ).read_text(encoding="utf-8")

        def setup_node_pin(text: str) -> str:
            match = re.search(r"actions/setup-node@([0-9a-f]{40})", text)
            self.assertIsNotNone(match)
            return match.group(1)  # type: ignore[union-attr]

        self.assertEqual(setup_node_pin(online), setup_node_pin(platform))

    def test_metric_engine_variant_is_explicitly_wired_to_hosted_job(self) -> None:
        actual = (SCRIPT.parents[2] / ".github/workflows/online-t4-gates.yml").read_text(encoding="utf-8")
        self.workflow.write_text(actual, encoding="utf-8")
        registered = {"metric-service-revision-lifecycle"}
        CHECK.validate_metric_engine_variant(self.repository, registered)
        before_job, metric_job, job_body = actual.partition("  metric-hosted-t4:\n")
        for missing in ("        default: postgresql\n", "          - tidb\n",
                        "      fail-fast: false\n",
                        "        metric_engine: ${{ fromJSON(github.event_name == 'schedule' && '[\"postgresql\",\"tidb\"]' || format('[\"{0}\"]', inputs.metric_engine)) }}\n",
                        "      group: online-t4-metric-service-revision-lifecycle-${{ matrix.metric_engine }}\n",
                        "      ADDP_ONLINE_METRIC_ENGINE_TYPE: ${{ matrix.metric_engine }}\n"):
            with self.subTest(missing=missing):
                if missing in ("        default: postgresql\n", "          - tidb\n"):
                    mutated = before_job.replace(missing, "", 1) + metric_job + job_body
                else:
                    mutated = before_job + metric_job + job_body.replace(missing, "", 1)
                self.assertNotEqual(mutated, actual)
                self.workflow.write_text(mutated, encoding="utf-8")
                with self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_metric_engine_variant(self.repository, registered)

    def test_discovers_hosted_profile_from_metadata(self) -> None:
        hosted = self.repository / "scripts/test/online-hosted-example-gate.sh"
        hosted.write_text(
            "# ADDP_ONLINE_SUITES=hosted-suite\n"
            "# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64\n",
            encoding="utf-8",
        )

        profiles = CHECK.load_deployment_profiles(self.repository)

        self.assertEqual(
            profiles["hosted-suite"], "github-hosted-linux-x86_64"
        )

    def test_node_metrics_requires_owned_regressions_and_manual_hosted_dispatch(self):
        root = SCRIPT.parents[2]
        paths = (
            "scripts/test/online-hosted-node-metrics-gate.sh", "scripts/test/platform-node-metrics-online.py",
            "scripts/test/platform-node-metrics-online_test.py", "scripts/test/platform-node-metrics-fixture.py",
            "scripts/test/platform-node-metrics-fixture_test.py", "scripts/test/online-hosted-node-metrics-gate_test.py",
            "system/backend/cmd/online-test-fixture/platform_metrics.go",
            "system/backend/cmd/online-test-fixture/platform_metrics_test.go", "scripts/infra/node-metrics.py",
            "Makefile", ".github/workflows/online-t4-gates.yml",
        )
        for relative in paths:
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(root / relative, target)
        CHECK.validate_platform_node_metrics_profile(self.repository, {"platform-node-metrics"})
        gate = self.repository / "scripts/test/online-hosted-node-metrics-gate.sh"
        original_gate = gate.read_text()
        for fragment in ('modules=(-monitor -gateway)', 'modules+=(-system)', 'scripts/dev/start.sh "${modules[@]}"',
                         'run_logged python3 scripts/test/platform-node-metrics-fixture.py standard-cleanup || status=1'):
            gate.write_text(original_gate.replace(fragment, "removed"))
            with self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_platform_node_metrics_profile(self.repository, {"platform-node-metrics"})
        gate.write_text(original_gate)
        original = self.workflow.read_text()
        for changed in (
            original.replace("github.event_name == 'workflow_dispatch' && inputs.suite == 'platform-node-metrics'", "github.event_name == 'schedule'"),
            original.replace("&& inputs.suite != 'platform-node-metrics'", ""),
            original.replace("      node_metrics_case:\n", "      removed_metrics_case:\n"),
            original.replace("          - cpu-pressure\n", "          - unbounded-pressure\n"),
            original.replace("          - host-admission\n", ""),
            original.replace("          - redis-engine-admission\n", ""),
            original.replace("          - meta-workers\n", ""),
            original.replace("          - transfer-workers\n", ""),
            original.replace("          - quality-workers\n", ""),
            original.replace("          - service-availability\n", ""),
            original.replace("          - standard-startup\n", ""),
            original.replace("ADDP_ONLINE_NODE_METRICS_CASE: ${{ inputs.node_metrics_case }}", "ADDP_ONLINE_NODE_METRICS_CASE: regression"),
        ):
            self.workflow.write_text(changed)
            with self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_platform_node_metrics_profile(self.repository, {"platform-node-metrics"})
        self.workflow.write_text(original)
        makefile = self.repository / "Makefile"
        original = makefile.read_text()
        makefile.write_text(original.replace("test-node-metrics-online-runner", ""))
        with self.assertRaises(CHECK.RegistrationError):
            CHECK.validate_platform_node_metrics_profile(self.repository, {"platform-node-metrics"})
        makefile.write_text(original)
        (self.repository / "scripts/test/platform-node-metrics-online_test.py").unlink()
        with self.assertRaises(CHECK.RegistrationError):
            CHECK.validate_platform_node_metrics_profile(self.repository, {"platform-node-metrics"})

    def prepare_orchestrator_profile(self):
        root = SCRIPT.parents[2]
        for relative in (
            "scripts/test/online-hosted-orchestrator-gate.sh",
            "scripts/test/orchestrator-execution-online.py",
            "scripts/test/orchestrator-scheduled-file-online.py",
            "scripts/test/orchestrator-scheduled-file-online_test.py",
            "scripts/test/orchestrator-execution-online_test.py",
            "scripts/test/orchestrator-execution-faults.py",
            "scripts/test/orchestrator-execution-faults_test.py",
            "scripts/test/online-hosted-orchestrator-gate_test.py",
            "business/scripts/online-metric-postgres-fixture.sh",
            "Makefile",
            ".github/workflows/online-t4-gates.yml",
        ):
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(root / relative, target)

    def test_orchestrator_profile_is_hosted_manual_and_uses_real_owners(self):
        self.prepare_orchestrator_profile()
        CHECK.validate_orchestrator_execution_profile(self.repository, {"orchestrator-execution"})
        gate = self.repository / "scripts/test/online-hosted-orchestrator-gate.sh"
        gate.write_text(gate.read_text().replace("-meta -orchestrator -monitor", "-orchestrator"))
        with self.assertRaisesRegex(CHECK.RegistrationError, "-meta -orchestrator -monitor"):
            CHECK.validate_orchestrator_execution_profile(self.repository, {"orchestrator-execution"})

    def test_orchestrator_fault_tests_cannot_be_removed_from_the_owner_entry(self):
        self.prepare_orchestrator_profile()
        makefile = self.repository / "Makefile"
        text = makefile.read_text()
        for missing in ("test-orchestrator-online-runner", "scripts/test/orchestrator-execution-faults_test.py",
                        "scripts/test/orchestrator-scheduled-file-online_test.py"):
            with self.subTest(missing=missing):
                makefile.write_text(text.replace(missing, ""))
                with self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_orchestrator_execution_profile(self.repository, {"orchestrator-execution"})

    def test_orchestrator_scheduled_source_requires_main_ancestry(self):
        self.prepare_orchestrator_profile()
        original = self.workflow.read_text()
        self.workflow.write_text(original.replace(
            'git merge-base --is-ancestor "$ADDP_ONLINE_ORCHESTRATOR_SOURCE_COMMIT" "$DISPATCH_SHA"', 'true'))
        with self.assertRaisesRegex(CHECK.RegistrationError, "scheduled file Orchestrator source freeze"):
            CHECK.validate_orchestrator_execution_profile(self.repository, {"orchestrator-execution"})

    def test_orchestrator_cannot_start_nightly_or_also_target_personal_runner(self):
        self.prepare_orchestrator_profile()
        original = self.workflow.read_text()
        manual = "    if: github.event_name == 'workflow_dispatch' && inputs.suite == 'orchestrator-execution'"
        self.workflow.write_text(original.replace(manual, "    if: github.event_name == 'schedule'"))
        with self.assertRaisesRegex(CHECK.RegistrationError, "manual Hosted"):
            CHECK.validate_orchestrator_execution_profile(self.repository, {"orchestrator-execution"})
        self.workflow.write_text(original.replace("&& inputs.suite != 'orchestrator-execution'", ""))
        with self.assertRaisesRegex(CHECK.RegistrationError, "self-hosted"):
            CHECK.validate_orchestrator_execution_profile(self.repository, {"orchestrator-execution"})

    def test_discovers_owner_managed_profile_from_metadata(self) -> None:
        owner_managed = self.repository / "scripts/test/online-owner-managed-example-gate.sh"
        owner_managed.write_text(
            "# ADDP_ONLINE_SUITES=licensed-suite\n"
            "# ADDP_ONLINE_RUNNER=owner-managed-linux-x86_64\n",
            encoding="utf-8",
        )

        profiles = CHECK.load_deployment_profiles(self.repository)

        self.assertEqual(profiles["licensed-suite"], "owner-managed-linux-x86_64")

    def test_rejects_hosted_profile_without_runner_metadata(self) -> None:
        hosted = self.repository / "scripts/test/online-hosted-example-gate.sh"
        hosted.write_text(
            "# ADDP_ONLINE_SUITES=hosted-suite\n", encoding="utf-8"
        )

        with self.assertRaisesRegex(CHECK.RegistrationError, "Hosted Online metadata"):
            CHECK.load_deployment_profiles(self.repository)

    def test_rejects_missing_deployment_profile(self) -> None:
        script = self.repository / "scripts/test/online-host-gate.sh"
        script.write_text(
            script.read_text(encoding="utf-8").replace(
                "  second-suite)\n    START_TARGET=-model\n    ;;\n", ""
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "do not match"):
            CHECK.check_registration(self.repository)

    def test_rejects_nightly_schedule_before_first_real_run(self) -> None:
        self.workflow.write_text(
            self._workflow().replace(
                "  workflow_dispatch:\n", "  schedule:\n    - cron: '0 1 * * *'\n  workflow_dispatch:\n"
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "must remain manual"):
            CHECK.check_registration(self.repository)

    def test_rejects_self_hosted_job_without_manual_dispatch_guard(self) -> None:
        self.workflow.write_text(
            self._workflow().replace(
                "    if: github.event_name == 'workflow_dispatch'\n", ""
            ),
            encoding="utf-8",
        )

        with self.assertRaisesRegex(
            CHECK.RegistrationError, "workflow_dispatch or a fixed schedule"
        ):
            CHECK.check_registration(self.repository)

    def test_rejects_self_hosted_job_with_repository_secret(self) -> None:
        self.workflow.write_text(
            self._workflow().replace(
                "      ADDP_ONLINE_ENV_FILE: ${{ vars.ADDP_ONLINE_ENV_FILE }}\n",
                "      ADDP_ONLINE_ENV_FILE: ${{ vars.ADDP_ONLINE_ENV_FILE }}\n"
                "      FORBIDDEN_SECRET: ${{ secrets.FORBIDDEN_SECRET }}\n",
            ),
            encoding="utf-8",
        )

        with self.assertRaisesRegex(
            CHECK.RegistrationError, "must not receive repository secrets"
        ):
            CHECK.check_registration(self.repository)

    def test_rejects_self_hosted_job_with_unpinned_action(self) -> None:
        self.workflow.write_text(
            self._workflow().replace(
                "actions/upload-artifact@0123456789abcdef0123456789abcdef01234567",
                "actions/upload-artifact@v7",
            ),
            encoding="utf-8",
        )

        with self.assertRaisesRegex(CHECK.RegistrationError, "immutable commit SHA"):
            CHECK.check_registration(self.repository)

    def test_rejects_online_workflow_with_write_token(self) -> None:
        self.workflow.write_text(
            self._workflow().replace("contents: read", "contents: write"),
            encoding="utf-8",
        )

        with self.assertRaisesRegex(CHECK.RegistrationError, "permissions"):
            CHECK.check_registration(self.repository)

    def test_rejects_graduated_nightly_suite_without_workflow_schedule(self) -> None:
        gate = self.repository / "scripts/test/online-gate.py"
        gate.write_text(
            gate.read_text(encoding="utf-8")
            .replace(
                "    services: tuple[tuple[str, str], ...]\n",
                "    services: tuple[tuple[str, str], ...]\n"
                "    nightly: bool = False\n",
            )
            .replace(
                '"second-suite": Suite(("second",), (("gateway", "GATEWAY_URL"),)),',
                '"second-suite": Suite('
                '("second",), (("gateway", "GATEWAY_URL"),), nightly=True),',
            ),
            encoding="utf-8",
        )

        with self.assertRaisesRegex(CHECK.RegistrationError, "nightly suite"):
            CHECK.check_registration(self.repository)

    def test_rejects_nightly_job_without_fixed_suite_concurrency(self) -> None:
        gate = self.repository / "scripts/test/online-gate.py"
        gate.write_text(
            gate.read_text(encoding="utf-8")
            .replace(
                "    services: tuple[tuple[str, str], ...]\n",
                "    services: tuple[tuple[str, str], ...]\n"
                "    nightly: bool = False\n",
            )
            .replace(
                '"second-suite": Suite(("second",), (("gateway", "GATEWAY_URL"),)),',
                '"second-suite": Suite('
                '("second",), (("gateway", "GATEWAY_URL"),), nightly=True),',
            ),
            encoding="utf-8",
        )
        self.workflow.write_text(
            self._workflow()
            .replace(
                "  workflow_dispatch:\n",
                "  schedule:\n    - cron: '0 1 * * *'\n  workflow_dispatch:\n",
            )
            .replace(
                "  online:\n",
                "  online:\n"
                "    if: github.event_name == 'schedule'\n"
                "    env:\n"
                "      ONLINE_SUITE_INPUT: second-suite\n",
            ),
            encoding="utf-8",
        )

        with self.assertRaisesRegex(CHECK.RegistrationError, "concurrency group"):
            CHECK.check_registration(self.repository)

    def test_repository_schedules_graduated_hosted_profiles(self) -> None:
        repository = SCRIPT.parents[2]

        registry = CHECK.load_suite_registry(repository)
        nightly = CHECK.load_nightly_suites(registry)

        self.assertEqual(
            nightly,
            {
                "compose-public-origin",
                "opengauss-consumer-flow",
                "metric-service-revision-lifecycle",
            },
        )
        CHECK.check_registration(repository)

    def test_rejects_workflow_without_readiness_check(self) -> None:
        self.workflow.write_text(
            self._workflow().replace(
                "      - env:\n"
                "          ADDP_ONLINE_ARTIFACT_DIR: "
                "${{ runner.temp }}/addp-online-${{ github.run_id }}\n"
                "        run: bash scripts/test/online-host-gate.sh --check-only\n",
                "",
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "--check-only"):
            CHECK.check_registration(self.repository)

    def test_rejects_runner_context_in_job_level_environment(self) -> None:
        self.workflow.write_text(
            self._workflow().replace(
                "    steps:\n",
                "    env:\n"
                "      ADDP_ONLINE_ARTIFACT_DIR: ${{ runner.temp }}/invalid\n"
                "    steps:\n",
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "job-level env"):
            CHECK.check_registration(self.repository)

    def test_requires_artifact_directory_on_both_lifecycle_steps(self) -> None:
        self.workflow.write_text(
            self._workflow().replace(
                "      - env:\n"
                "          ADDP_ONLINE_ARTIFACT_DIR: "
                "${{ runner.temp }}/addp-online-${{ github.run_id }}\n"
                "        run: bash scripts/test/online-host-gate.sh\n",
                "      - run: bash scripts/test/online-host-gate.sh\n",
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "both lifecycle steps"):
            CHECK.check_registration(self.repository)

    def test_rejects_host_gate_without_shared_environment_preflight(self) -> None:
        script = self.repository / "scripts/test/online-host-gate.sh"
        script.write_text(
            script.read_text(encoding="utf-8").replace(
                "python3 scripts/test/online-preflight.py --environment-only\n", ""
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "environment-only"):
            CHECK.check_registration(self.repository)

    def test_rejects_module_registry_suite_without_formal_process_profile(self) -> None:
        gate = self.repository / "scripts/test/online-gate.py"
        gate.write_text(
            gate.read_text(encoding="utf-8").replace(
                '"first-suite"', '"module-registry-recovery"'
            ),
            encoding="utf-8",
        )
        host = self.repository / "scripts/test/online-host-gate.sh"
        host.write_text(
            host.read_text(encoding="utf-8").replace(
                "first-suite", "module-registry-recovery"
            ),
            encoding="utf-8",
        )
        self.workflow.write_text(
            self.workflow.read_text(encoding="utf-8").replace(
                "first-suite", "module-registry-recovery"
            ),
            encoding="utf-8",
        )

        with self.assertRaisesRegex(CHECK.RegistrationError, "process profile is missing"):
            CHECK.check_registration(self.repository)

    def test_module_profile_requires_force_stage_and_observer_configuration(self):
        source = Path(__file__).resolve().parents[2]
        paths = ("scripts/test/online-hosted-module-registry-gate.sh", "scripts/dev/stop-exact-process.sh",
                 "scripts/test/module-lifecycle-process-online.py", "scripts/dev/start.sh")
        for relative in paths:
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text((source / relative).read_text())
        CHECK.validate_module_registry_process_profile(self.repository, {"module-registry-recovery"})
        host = self.repository / paths[0]
        original = host.read_text()
        for fragment in ('bash scripts/dev/stop-exact-process.sh --force -"$backend_module"',
                         "observe_with_identity backend-restarted",
                         'source "$IDENTITY_ENV"', "ADDP_HOST_NODE_IPS"):
            with self.subTest(fragment=fragment):
                host.write_text(original.replace(fragment, "REMOVED"))
                with self.assertRaisesRegex(CHECK.RegistrationError, "process profile is missing"):
                    CHECK.validate_module_registry_process_profile(self.repository, {"module-registry-recovery"})
        host.write_text(original)

    def test_requires_consumer_engine_recovery_lifecycle_and_browser_assets(self) -> None:
        gate = self.repository / "scripts/test/online-gate.py"
        gate.write_text(
            gate.read_text(encoding="utf-8").replace(
                '"first-suite"', '"consumer-engine-recovery"'
            ),
            encoding="utf-8",
        )
        host = self.repository / "scripts/test/online-host-gate.sh"
        host.write_text(
            host.read_text(encoding="utf-8").replace(
                "first-suite", "consumer-engine-recovery"
            )
            + "\nbash business/scripts/online-engine-fixture.sh start\n"
            + "bash business/scripts/online-engine-fixture.sh stop\n"
            + "bash scripts/dev/start.sh\n"
            + "playwright install chromium\n"
            + "python3 scripts/test/consumer-process-stability-online.py\n"
            + "python3 scripts/test/consumer-engine-recovery-online.py --restore-only\n",
            encoding="utf-8",
        )
        self.workflow.write_text(
            self.workflow.read_text(encoding="utf-8").replace(
                "first-suite", "consumer-engine-recovery"
            ),
            encoding="utf-8",
        )
        required = (
            "business/scripts/online-engine-fixture.sh",
            "scripts/test/consumer-engine-recovery-online.py",
            "scripts/test/consumer-process-stability-online.py",
            "console/frontend/playwright.online.config.js",
            "console/frontend/e2e/online/consumer-engine-recovery.spec.js",
        )
        for relative in required:
            path = self.repository / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            content = "ADDP_ONLINE_HOST --env-file /dev/null business-postgres\n" if relative.startswith("business/") else "fixture\n"
            path.write_text(content, encoding="utf-8")

        CHECK.check_registration(self.repository)
        host.write_text(
            host.read_text(encoding="utf-8").replace(
                "python3 scripts/test/consumer-engine-recovery-online.py --restore-only\n",
                "",
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "process profile is missing"):
            CHECK.check_registration(self.repository)

    def test_requires_workbench_mysql_fixture_and_owner_suite(self) -> None:
        gate = self.repository / "scripts/test/online-gate.py"
        gate.write_text(
            gate.read_text(encoding="utf-8").replace(
                '"first-suite"', '"workbench-service-consumption"'
            ),
            encoding="utf-8",
        )
        host = self.repository / "scripts/test/online-host-gate.sh"
        host.write_text(
            host.read_text(encoding="utf-8").replace(
                "first-suite)\n    START_TARGET=-system",
                "workbench-service-consumption)\n    START_TARGET=-all",
            )
            + "\nSYSTEM_URL GATEWAY_URL SERVICE_URL WORKBENCH_URL CONSOLE_URL\n"
            + "ADDP_ONLINE_TEST_USER_USERNAME ADDP_ONLINE_TEST_USER_PASSWORD\n"
            + "ADDP_ONLINE_TEST_TENANT_ADMIN_ACCESS_TOKEN\n"
            + "ADDP_ONLINE_WORKBENCH_MYSQL_ENGINE_ID\n"
            + "bash business/scripts/online-workbench-mysql-fixture.sh start\n"
            + "bash business/scripts/online-workbench-mysql-fixture.sh stop\n"
            + 'bash scripts/dev/start.sh "$START_TARGET"\n'
            + "playwright install chromium\n",
            encoding="utf-8",
        )
        self.workflow.write_text(
            self.workflow.read_text(encoding="utf-8").replace(
                "first-suite", "workbench-service-consumption"
            ),
            encoding="utf-8",
        )
        fixture = self.repository / "business/scripts/online-workbench-mysql-fixture.sh"
        fixture.parent.mkdir(parents=True, exist_ok=True)
        fixture.write_text(
            "ADDP_ONLINE_HOST --env-file /dev/null business-mysql "
            "REVOKE ALL PRIVILEGES, GRANT OPTION GRANT SELECT ON\n",
            encoding="utf-8",
        )
        owner = self.repository / "scripts/test/workbench-service-consumption-online.py"
        owner.write_text("fixture\n", encoding="utf-8")
        for relative in (
            "console/frontend/playwright.online.config.js",
            "console/frontend/e2e/online/workbench-service-consumption.spec.js",
        ):
            path = self.repository / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture\n", encoding="utf-8")

        CHECK.check_registration(self.repository)
        owner.unlink()
        with self.assertRaisesRegex(CHECK.RegistrationError, "requires"):
            CHECK.check_registration(self.repository)

    def test_plaintext_hosted_contract_rejects_drift_and_old_route(self):
        root = SCRIPT.parents[2]
        paths = ("scripts/test/online-hosted-security-gate.sh", "scripts/test/online-host-gate.sh",
                 ".github/workflows/online-t4-gates.yml", "Makefile", "business/scripts/online-security-owner-fixture.sh",
                 "scripts/test/security-plaintext-access-online.py", "system/backend/cmd/online-test-fixture/main.go",
                 "console/frontend/e2e/online/security-plaintext-access.spec.js",
                 "scripts/test/security-transfer-protection-online.py")
        for relative in paths:
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text((root / relative).read_text())
        registered = {"security-plaintext-access"}
        CHECK.validate_security_plaintext_access_profile(self.repository, registered)
        for relative, fragment in self.contract_mutations(((paths[0], "# ADDP_ONLINE_SUITES=security-plaintext-access"),
                                   (paths[5], "review-queue?scope=pending"),
                                   (paths[5], "revoked_applicant"),
                                   (paths[5], 'addp.security-plaintext-access-online/v6'),
                                   (paths[5], 'validate_develop_scope_report('),
                                   (paths[5], 'same_history_masked_at_expiry'),
                                   (paths[5], 'same_history_masked_at_revocation'),
                                   (paths[5], 'manager_grant_independent'),
                                   (paths[7], 'multi_outlet_request_verified'),
                                   (paths[5], 'outage = exercise_security_unavailability('),
                                   (paths[5], 'run_security_lifecycle(repository, "stop", deadline)'),
                                   (paths[5], 'run_security_lifecycle(repository, "start", deadline)'),
                                   (paths[5], 'connection_refusals'),
                                   (paths[8], 'def require_hosted_security_lifecycle('),

                                   (paths[6], "plaintextApproverPermissions"),
                                   (paths[6], "ADDP_ONLINE_TEST_APPROVER_PASSWORD"),
                                   (paths[5], 'report["browser"] = run_plaintext_browser('),
                                   (paths[7], "revocation_from_security_ui"),
                                   (paths[7], "expired_history_verified"),
                                   (paths[7], "target.projection_acknowledged === true"),
                                   (paths[7], "await synchronized"),
                                   (paths[7], "await secondSynchronized"),
                                   (paths[7], "state.started = true"),
                                   (paths[2], "&& inputs.suite != 'security-plaintext-access'"))):
            with self.subTest(fragment=fragment):
                target = self.repository / relative
                original = target.read_text()
                target.write_text(original.replace(fragment, "REMOVED"))
                try:
                    with self.assertRaises(CHECK.RegistrationError):
                        CHECK.validate_security_plaintext_access_profile(self.repository, registered)
                finally:
                    target.write_text(original)
        profiles = CHECK.load_deployment_profiles(self.repository)
        self.assertEqual(profiles['security-plaintext-access'], 'github-hosted-linux-x86_64')
        self.assertEqual(profiles['security-mysql-owner-protection'], 'github-hosted-linux-x86_64')
        host = self.repository / paths[1]
        host.write_text(host.read_text() + "\nsecurity-plaintext-access)\n")
        with self.assertRaisesRegex(CHECK.RegistrationError, 'self-hosted route'):
            CHECK.validate_security_plaintext_access_profile(self.repository, registered)

    def test_requires_mysql_four_owner_protection_fixtures_and_contract(self) -> None:
        root = SCRIPT.parents[2]
        for relative in (
            "scripts/test/online-hosted-security-gate.sh", "scripts/test/online-host-gate.sh",
            ".github/workflows/online-t4-gates.yml", "Makefile",
            "business/scripts/online-security-owner-fixture.sh",
            "scripts/test/security-mysql-owner-protection-online.py",
            "scripts/test/security-transfer-protection-online.py",
            "scripts/test/online-gate.py",
            "console/frontend/e2e/online/security-manager-export.spec.js",
        ):
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(root / relative, target)
        registered = {"security-mysql-owner-protection"}
        CHECK.validate_security_mysql_owner_protection_profile(self.repository, registered)
        for relative, fragment, message in (
            (".github/workflows/online-t4-gates.yml", "      security_source_commit:\n", "Security fixed source"),
            (".github/workflows/online-t4-gates.yml", '[[ -z "$SOURCE_COMMIT" || "$SOURCE_COMMIT" =~ ^[0-9a-f]{40}$ ]]', "Security fixed source"),
            (".github/workflows/online-t4-gates.yml", '[[ -z "$SOURCE_COMMIT" || "$SUITE" == security-mysql-owner-protection ]]', "Security fixed source"),
            (".github/workflows/online-t4-gates.yml", 'ref: ${{ inputs.security_source_commit || github.sha }}', "Security fixed source"),
            (".github/workflows/online-t4-gates.yml", '[ "$(git rev-parse HEAD)" = "$SOURCE_COMMIT" ]', "Security fixed source"),
            (".github/workflows/online-t4-gates.yml", 'git merge-base --is-ancestor "$SOURCE_COMMIT" "$DISPATCH_COMMIT"', "Security fixed source"),
            ("scripts/test/online-hosted-security-gate.sh", "before_online_application_stop() (", "Hosted profile is missing"),
            ("scripts/test/online-hosted-security-gate.sh", "scripts/test/security-mysql-owner-protection-online.py --cleanup-record-grants", "Hosted profile is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'database != "security_fixture"', "metadata preparation is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'target(mongo, "Outdoor", "Persons", "collection")', "metadata preparation is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'for name in (SOURCE_TABLE, BANK_SOURCE)', "metadata preparation is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'len(state["pending"]) > 6', "metadata preparation is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'row not in state["issued"]', "metadata preparation is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"rollback_verified"', "owner contract is missing"),
            ("scripts/test/online-hosted-security-gate.sh", "playwright install --with-deps chromium", "Hosted profile is missing"),
            ("scripts/test/online-hosted-security-gate.sh", 'go work init "${go_modules[@]}"', "Hosted profile is missing"),
            ("scripts/test/online-hosted-security-gate.sh", 'cp "$ROOT_DIR/go.work.sum" "${GOWORK}.sum"', "Hosted profile is missing"),
            ("scripts/test/online-hosted-security-gate.sh", 'GOMODCACHE="$ROOT_DIR/.gomodcache"', "Hosted profile is missing"),
            ("scripts/test/online-hosted-security-gate.sh", "-transfer -graph -monitor", "Hosted profile is missing"),
            ("scripts/test/online-gate.py", '("monitor", "MONITOR_URL"),', "must preflight Monitor"),
            ("scripts/test/security-mysql-owner-protection-online.py", "run_export_browser(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "wait_for_technical_field(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "SUPPORT.require_hosted_security_lifecycle(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "exercise_restart_recovery(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"verified_before_rescan"', "must dispatch and validate"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "verifyDevelopProtectionRefusal(", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "develop_refusal_diagnostic_verified", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "verifyServiceTransferProtectionRefusal(", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "verifyTransferResultProtection(", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "transfer_result_target_unchanged", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "transfer_result_baseline_restored", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "security-transfer-result-monitor.png", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "service_old_preview_cleared", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "output_protection_permanent_restored", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "output_browser_residual_resources", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "security-transfer-protection-monitor.png", "export browser contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", "validate_develop_protection_refusal(", "must dispatch and validate"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "technical_field_search_verified", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "verifyResourceCombinationFilters(", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "resource_filters_read_only", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "browser_session_rebound_verified", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "security-manager-field-search.png", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "execution.triggered_by", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "download.delete()", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "format: 'csv'", "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", "csv.DictReader", "export browser contract is missing"),
            ("business/scripts/online-security-owner-fixture.sh", "container ownership mismatch", "fixture contract is missing"),
            ("business/scripts/online-security-owner-fixture.sh", "fixture.Persons.insertMany", "fixture contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", "exercise_mongodb_algorithms(", "owner contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"mongodb_algorithms"', "owner contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", "verify_mongodb_raw_export(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "verify_mongodb_query_transfer(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "validate_transfer_protection_refusal(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "validate_service_protection_refusal(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"target_empty_before_and_after"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"query_output_lineage_unresolved"', "must dispatch and validate"),
            ("business/scripts/online-security-owner-fixture.sh", "addp_online_security.mongodb_query_denied", "fixture contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"addp.security-mysql-owner-protection-online/v46"', "must dispatch and validate"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", 'addp.security-manager-export-browser/v10', "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", 'checkServiceExpiryPreview(', "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", 'selectServiceLanguage(', "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", 'service_chinese_expiry_verified', "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", 'service_chinese_recovery_verified', "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", 'security-service-protection-refusal-zh-cn.png', "export browser contract is missing"),
            ("console/frontend/e2e/online/security-manager-export.spec.js", 'security-service-protection-restored-zh-cn.png', "export browser contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"postgres_transfer_join": postgres_transfer_join', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'postgres_grouped_outputs = exercise_postgres_grouped_outputs(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"postgres_grouped_outputs": postgres_grouped_outputs', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"history_default_verified": True', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"live_result_verified": True', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'postgres_grouped_outputs["deleted_resources"]', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'join_result = verify_service_join_eligibility(client, fresh, join_prepared)', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"postgres_join_eligibility": join_result', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'service_role_membership_expiry = exercise_service_role_membership_expiry(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'develop_role_membership_expiry = exercise_develop_role_membership_expiry(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'transfer_role_membership_expiry = exercise_transfer_role_membership_expiry(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'retained_export_sessions=2', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"export_bff_role_reason_preserved": True', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"export_refusal_cache_control": export_cache_refusals', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"cache_control": {"create": create_cache, "status": status_cache, "file": file_cache}', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "def export_no_store(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "default_export_protection = exercise_default_export_protection(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"default_export_protection": default_export_protection', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", "def default_export_refusals(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"same_access_session_valid"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"functional_permissions_and_authorization_version_unchanged"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'timed_assignment_cleanup="expired"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'service_role_membership_revocation = exercise_service_role_membership_revocation(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"old_session_http_status": 401', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"functional_permissions_unchanged"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"policy_projection_and_saved_choice_unchanged_at_refusal"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'eligibility_assignment_revoked=True', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"old_cursor_refusals"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'service_role_cursor_revocation = exercise_service_role_cursor_revocation(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'service_sql_role_cursor_revocation = exercise_service_role_cursor_revocation(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"service_sql_role_cursor_revocation": service_sql_role_cursor_revocation', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'service_sql_parameter_role_cursor_revocation = exercise_service_role_cursor_revocation(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"service_sql_parameter_role_cursor_revocation": service_sql_parameter_role_cursor_revocation', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'config_type="sql", parameters={"minimum_id": 1})', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'def prepare_service_sql_eligibility(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'sql_prepared = prepare_service_sql_eligibility(reader,', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'sql_prepared = prepare_service_sql_eligibility(active_reader,', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'sql_result = verify_service_sql_eligibility(fresh,', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'sql_result = verify_service_sql_eligibility(active_reader,', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"sql_eligibility": sql_result', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'cleanup_service_sql_eligibility(client, sql_service_ids, failure)', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"no_cursor_csv"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'service_sql_default_parameter_role_cursor_revocation = exercise_service_role_cursor_revocation(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"service_sql_default_parameter_role_cursor_revocation": service_sql_default_parameter_role_cursor_revocation', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'config_type="sql", parameters={}, parameter_default=1)', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"default_resolution"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"resolved_default_equivalence_verified"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"omitted_cursor_explicit_continuation"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"explicit_cursor_omitted_continuation"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"explicit_default_parameter_refusals"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'def verify_service_published_default_revision(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"published_default_revision"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'default_revision = verify_service_published_default_revision(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"named_parameter_defaults": {"minimum_id": 2}', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"continuation_checks"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"reference_rows": 4', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"combined_ids": joined', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"omitted_cursor_explicit_second"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"explicit_cursor_omitted_second"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"changed_parameter_refusals"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"invalid_default_updates"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"unchanged_default_cursor"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"option_domains_preserved"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'def verify_service_string_default_revision(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'string_revision = verify_service_string_default_revision(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"string_default_revision"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'def wait_for_postgres_item_scan(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"postgres_refresh_scope"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"target_scan_execution_ids"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'scan_preparation=True', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'wait_for_scan(authorizer,', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'scan_depth="basic"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"integer_outside_options"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"string_outside_options"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"mixed_partial_invalid"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"complete_definition_unchanged"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"invalid_named_parameter_defaults"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"integer_parameter_changed"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"string_parameter_changed"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"minimum_code", "type": "string"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"csv_pagination_headers_verified"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'control_first, control_cursor, control_version = assert_service_role_page(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"default_revision_persisted"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"immutable_declarations_preserved"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"parameter_boundary_checks"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"continuation_parameters_bound"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'deadline, config_type="sql")', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"default_csv_restored_exactly"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"created_resources": 14 + len(task_ids)', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"deleted_resources": 14 + len(task_ids)', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"valid_old_cursor_continuation"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"explicit_removal_default_recovery"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"develop_wildcard"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"develop_mixed_wildcard"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"develop_page_wildcard"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"service_sql_page"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"computed_outputs"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"history_result_absent"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"protection_computed_output_unsupported"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"protection_lineage_unverified"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"protection_expired"', "must dispatch and validate"),
            ('scripts/test/security-mysql-owner-protection-online.py', 'develop_refusal_with_history(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', 'def protection_reason_matrix(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', 'bank_outlet_refusals(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', 'transfer_refusal_with_history(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', 'validate_manager_protection_refusal(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"protection_reason_matrix"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"protocol_only"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"coverage_counts"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', 'exercise_enrolling_refusal(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', 'exercise_bank_card_refusal_causes(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', 'run_bank_schema_fixture(', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"protection_not_ready"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"protection_schema_mismatch"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"protection_operation_unsupported"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"refusal_causes"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"schema_restored"', 'must dispatch and validate'),
            ('scripts/test/security-mysql-owner-protection-online.py', '"additional_refusals"', 'must dispatch and validate'),
            ('console/frontend/e2e/online/security-manager-export.spec.js', 'verifyAdditionalProtectionHistories(', 'export browser contract is missing'),
            ('console/frontend/e2e/online/security-manager-export.spec.js', 'additional_protection_histories_verified', 'export browser contract is missing'),
            ('console/frontend/e2e/online/security-manager-export.spec.js', 'additional_protection_monitors_verified', 'export browser contract is missing'),
            ('console/frontend/e2e/online/security-manager-export.spec.js', 'additional_protection_refusal_count', 'export browser contract is missing'),
            ('business/scripts/online-security-owner-fixture.sh', 'bank-schema-add|bank-schema-remove', 'fixture contract is missing'),
            ('business/scripts/online-security-owner-fixture.sh', '_security_drift_probe', 'fixture contract is missing'),
            ('business/scripts/online-security-owner-fixture.sh', 'ADD COLUMN', 'fixture contract is missing'),
            ('business/scripts/online-security-owner-fixture.sh', 'DROP COLUMN', 'fixture contract is missing'),
            ("scripts/test/security-mysql-owner-protection-online.py", '"SELECT b.* FROM "', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"independent_outlet_fields"', "must dispatch and validate"),
            ("business/scripts/online-security-owner-fixture.sh", "CREATE TABLE bank_card_accounts", "fixture contract is missing"),
            ("business/scripts/online-security-owner-fixture.sh", "addp_online_security.bank_card_transfer", "fixture contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", "exercise_bank_card_metadata(", "owner contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"negative_fields_not_detected"', "owner contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", "exercise_explicit_rediscovery(", "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"explicit_rediscovery"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"all_current_revisions_acknowledged"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", '"security.enrollment.update"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'outage = exercise_owner_unavailability(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'case["security_unavailability"] = exercise_owner_unavailability(', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'owner_processes_unchanged', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'diagnostics.get("code") != "query_output_lineage_unresolved"', "must dispatch and validate"),
            ("scripts/test/security-mysql-owner-protection-online.py", 'SUPPORT.run_security_lifecycle(repository, "stop", deadline)', "must dispatch and validate"),

            ("business/scripts/online-security-owner-fixture.sh", 'sourceVersion: NumberLong("9007199254740993")', "fixture contract is missing"),
            ("scripts/test/security-mysql-owner-protection-online.py", "def initialize_postgres_read_grants(", "owner contract is missing"),
            ("scripts/test/online-hosted-security-gate.sh", "ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN", "Hosted profile is missing"),
            ("scripts/test/online-hosted-security-gate.sh", "security-mongodb.json", "Hosted profile is missing"),
            (".github/workflows/online-t4-gates.yml", "&& inputs.suite != 'security-mysql-owner-protection'", "must not also dispatch"),
            ("Makefile", "online-hosted-security-gate_test.py", "regression must enter"),
        ):
            with self.subTest(fragment=fragment):
                path = self.repository / relative
                original = path.read_text()
                self.assertIn(fragment, original, f"missing mutation input: {relative}: {fragment}")
                path.write_text(original.replace(fragment, ""))
                try:
                    with self.assertRaisesRegex(CHECK.RegistrationError, message):
                        CHECK.validate_security_mysql_owner_protection_profile(self.repository, registered)
                finally:
                    path.write_text(original)
        owner = self.repository / "scripts/test/security-mysql-owner-protection-online.py"
        original = owner.read_text()
        for before, after in (
            ("postgres_engine_id: int,\n", "postgres_engine_id: int, mysql_engine_id: int,\n"),
            ("postgres_engine_id: int,\n", "postgres_engine_id: int, mongodb_engine_id: int,\n"),
            ("REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, tenant_id, targets, scan_preparation=True)",
             "REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, tenant_id, targets, scan_preparation=True, item_term='collection')"),
        ):
            with self.subTest(reintroduced_source_dependency=after):
                self.assertIn(before, original)
                owner.write_text(original.replace(before, after, 1))
                try:
                    with self.assertRaisesRegex(CHECK.RegistrationError, "must prepare only PostgreSQL"):
                        CHECK.validate_security_mysql_owner_protection_profile(self.repository, registered)
                finally:
                    owner.write_text(original)
        host = self.repository / "scripts/test/online-host-gate.sh"
        host.write_text(host.read_text() + "\nsecurity-mysql-owner-protection)\n")
        with self.assertRaisesRegex(CHECK.RegistrationError, "self-hosted route"):
            CHECK.validate_security_mysql_owner_protection_profile(self.repository, registered)

    def test_requires_transfer_field_lineage_services_proofs_and_cleanup(self) -> None:
        root = SCRIPT.parents[2]
        relatives = (
            "scripts/test/online-gate.py", "scripts/test/online-host-gate.sh",
            "scripts/test/online-hosted-transfer-gate.sh", "scripts/test/online-hosted-transfer-gate_test.py",
            ".github/workflows/online-t4-gates.yml", "Makefile",
            "scripts/test/transfer-relational-sql-etl-online.py", "scripts/test/transfer-relational-sql-etl-online_test.py",
            "scripts/test/online-transfer-relational-sql-etl-fixture_test.py",
            "business/scripts/online-transfer-relational-sql-etl-fixture.sh",
            "console/frontend/e2e/online/transfer-relational-sql-etl.spec.js",
            "transfer/backend/internal/planner/online_write_failure_contract_test.go",
            "system/backend/cmd/online-test-fixture/main.go",
            "system/backend/cmd/online-test-fixture/main_test.go",
        )
        for relative in relatives:
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(root / relative, target)
        registered = {"transfer-relational-sql-etl", "transfer-delimited-headers"}
        CHECK.validate_transfer_relational_sql_etl_profile(self.repository, registered)
        for relative, fragment in (
            ("Makefile", "go test ./internal/planner -run '^TestHostedWriteFailureTaskContract$$' -count=1"),
            ("transfer/backend/internal/planner/online_write_failure_contract_test.go", "ParseTableExportTaskSpec"),
            ("scripts/test/transfer-relational-sql-etl-online.py", '"meta.lineage.read"'),
            ("scripts/test/transfer-relational-sql-etl-online.py", "validate_mongodb_execution"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "validate_write_failure_physical"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "run_write_failures"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "PARTITION BY RANGE(id)"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "write_failure_details_verified: writeFailureDetailsVerified"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "addp.transfer-relational-sql-etl-online/v22"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "addp.mongodb-source-access/v3"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "ods_target_access"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "dim-table-access.json"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "dwd-table-access.json"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "orchestrated_chain"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "ExactRecordGrants"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "hidden_after_revoke"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "read private import initial authorization"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "validate_binary_physical"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "addp:type=bytes"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "verify_scan_trace_visibility"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "owner_visible_observations"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "peer_denials"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "addp.scan-trace-visibility/v2"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "meta_basic_scan_execution_id"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "addp.manager-object-upload/v2"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "run_manager_import"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "non_uploader_rejected"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "manager-private-import.json"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "physical_geometry_verified"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "validate_manager_import_browser"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "metadata_wait_verified"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "failure_ui_verified"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "validate_multi_source_execution"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "multi-source CTE/JOIN/UNION rows differ"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "verify_historical_schema"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "TYPE timestamp without time zone USING activity_date::timestamp"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "manager_evolved_schema_verified: true"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "addp.transfer-relational-sql-etl-browser/v7"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "validate_wide_graph"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "EXCEPT ALL"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "manager_wide_field_graph_verified: true"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "--tmpfs /data/db --tmpfs /data/configdb"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "manager_mongodb_field_graph_verified: true"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "expect(mongodbGraphRequests).toBe(1)"),
            ("scripts/test/transfer-relational-sql-etl-online.py", "cleanup_tasks(client"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "DROP TABLE IF EXISTS public.${NATIVE_DOWNSTREAM}"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "query_field_lineage_verified: true"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "expect(query.graph.field_lineage_status).toBe('complete')"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "expect(query.focused.edges).toHaveLength(1)"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "schema_snapshot_hash"),
            ("console/frontend/e2e/online/transfer-relational-sql-etl.spec.js", "verifyTaskConfigChecks"),
            ("system/backend/cmd/online-test-fixture/main.go", "grantTransferConfigCheckEngineReader"),
            ("business/scripts/online-transfer-relational-sql-etl-fixture.sh", "read-only configuration check created a target table"),
        ):
            with self.subTest(fragment=fragment):
                path = self.repository / relative
                original = path.read_text(encoding="utf-8")
                path.write_text(original.replace(fragment, ""), encoding="utf-8")
                with self.assertRaisesRegex(CHECK.RegistrationError, "contract is missing"):
                    CHECK.validate_transfer_relational_sql_etl_profile(self.repository, registered)
                path.write_text(original, encoding="utf-8")
        for relative, fragment, message in (
            ("scripts/test/online-hosted-transfer-gate.sh", "CONSOLE_URL=", "Hosted profile is missing"),
            ("scripts/test/online-hosted-transfer-gate.sh", "SECURITY_URL=", "Hosted profile is missing"),
            ("scripts/test/online-hosted-transfer-gate.sh", "-security ", "Hosted profile is missing"),
            ("scripts/test/online-hosted-transfer-gate.sh", "addp-transfer-mongodb-online-disposable", "Hosted profile is missing"),
            ("scripts/test/online-hosted-transfer-gate.sh", "export ADDP_ONLINE_TEST_MONGODB_ENGINE_ID", "Hosted profile is missing"),
            ("scripts/test/online-hosted-transfer-gate.sh", "ADDP_ONLINE_TRANSFER_MINIO_ENGINE_ID", "Hosted profile is missing"),
            ("scripts/test/online-hosted-transfer-gate.sh", "unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN", "Hosted profile is missing"),
            (".github/workflows/online-t4-gates.yml", "&& inputs.suite != 'transfer-relational-sql-etl'", "must not also dispatch"),
            (".github/workflows/online-t4-gates.yml", "|| inputs.suite == 'transfer-delimited-headers'", "manual Ubuntu"),
            (".github/workflows/online-t4-gates.yml", "&& inputs.suite != 'transfer-delimited-headers'", "must not also dispatch"),
            ("Makefile", "scripts/test/online-hosted-transfer-gate_test.py", "regression must enter"),
        ):
            with self.subTest(fragment=fragment):
                path = self.repository / relative
                original = path.read_text()
                path.write_text(original.replace(fragment, ""))
                with self.assertRaisesRegex(CHECK.RegistrationError, message):
                    CHECK.validate_transfer_relational_sql_etl_profile(self.repository, registered)
                path.write_text(original)
        host = self.repository / "scripts/test/online-host-gate.sh"
        host.write_text(host.read_text() + "\n# transfer-relational-sql-etl\n")
        with self.assertRaisesRegex(CHECK.RegistrationError, "must not keep a self-hosted"):
            CHECK.validate_transfer_relational_sql_etl_profile(self.repository, registered)

    def test_pmtiles_requires_manual_isolation_content_and_cleanup(self):
        source = SCRIPT.parents[2]
        paths = ('.github/workflows/online-t4-gates.yml', 'scripts/test/online-gate.py',
            'scripts/test/online-hosted-vector-pmtiles-gate.sh', 'scripts/utils/hosted-online.sh',
            'business/scripts/online-vector-pmtiles-fixture.py', 'scripts/test/vector-pmtiles-workflow-online.py',
            'console/frontend/e2e/online/vector-pmtiles-workflow.spec.js',
            'system/backend/cmd/online-test-fixture/main.go', 'Makefile')
        for relative in paths:
            destination = self.repository / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / relative, destination)
        CHECK.validate_vector_pmtiles_profile(self.repository, {'vector-pmtiles-workflow'})
        faults = [(paths[0], "inputs.suite != 'vector-pmtiles-workflow'"),
            (paths[2], '--wait-protection-owners develop,manager'),
            (paths[2], 'hosted_start_native_modules -security -develop -manager -monitor'),
            (paths[2], 'unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'),
            (paths[2], 'business.scripts.online-vector-pmtiles-fixture stop'),
            (paths[3], 'stop_online_product_runtime || status=1'),
            (paths[4], 'shared.owned(name, SUITE)'), (paths[4], 'reader.get(5, 26, 13)'),
            (paths[5], 'before_scans != after_scans'), (paths[5], 'before_graph != after_graph'),
            (paths[6], 'evidence.tile_sha256'), (paths[6], "value === 'no-store'"),
            (paths[8], 'test_online_pmtiles_fixture.py'),
            (paths[8], 'test_pmtiles_requires_manual_isolation_content_and_cleanup')]
        for relative, fragment in self.contract_mutations(faults):
            path = self.repository / relative
            original = path.read_text()
            self.assertIn(fragment, original)
            path.write_text(original.replace(fragment, 'omitted'))
            with self.subTest(relative=relative, fragment=fragment), self.assertRaises(CHECK.RegistrationError):
                CHECK.validate_vector_pmtiles_profile(self.repository, {'vector-pmtiles-workflow'})
            path.write_text(original)

    def test_raster_requires_manual_disposable_profile_and_registered_regressions(self) -> None:
        root = SCRIPT.parents[2]
        files = (
            "scripts/test/online-gate.py", "scripts/test/online-hosted-raster-gate.sh", "scripts/utils/hosted-online.sh",
            "business/scripts/online-raster-minio-fixture.py", "scripts/test/raster-workflow-online.py",
            "scripts/test/raster-image-export-online.py",
            "scripts/utils/hosted-product-runtime.sh",
            "console/frontend/e2e/online/raster-workflow.spec.js", "Makefile",
            ".github/workflows/online-t4-gates.yml",
        )
        for relative in files:
            destination = self.repository / relative
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(root / relative, destination)
        registered = {"raster-workflow"}
        CHECK.validate_raster_workflow_profile(self.repository, registered)
        faults = (
            (".github/workflows/online-t4-gates.yml", "      raster_case:", "      renamed_raster_case:"),
            (".github/workflows/online-t4-gates.yml", "ADDP_ONLINE_RASTER_CASE: ${{ inputs.raster_case }}", "ADDP_ONLINE_RASTER_CASE: full"),
            (".github/workflows/online-t4-gates.yml", "name: online-t4-raster-workflow-${{ inputs.raster_case }}-", "name: online-t4-raster-workflow-"),
            ("scripts/test/online-hosted-raster-gate.sh", "full|branch-lineage)", "full)"),
            ("scripts/test/raster-workflow-online.py", "report['source_scans']", "report['omitted_scans']"),
            ("scripts/utils/hosted-product-runtime.sh", "verify_online_product_runtime", "omitted_identity_check"),
            ("scripts/utils/hosted-online.sh", "stop_online_product_runtime || status=1", "true"),
            ("scripts/test/online-hosted-raster-gate.sh", "start_online_geopython_runtime", "start_native_runtime"),
            (".github/workflows/online-t4-gates.yml", "if: github.event_name == 'workflow_dispatch' && inputs.suite == 'raster-workflow'", "if: github.event_name == 'schedule'"),
            (".github/workflows/online-t4-gates.yml", "&& inputs.suite != 'raster-workflow'", ""),
            ("scripts/test/online-hosted-raster-gate.sh", "online-raster-minio-fixture.py stop", "true"),
            ("scripts/test/online-hosted-raster-gate.sh", "unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN", "true"),
            ("Makefile", "scripts/test/online-raster-minio-fixture_test.py", ""),
            ("Makefile", "test-raster-image-export-online-runner", ""),
            ("Makefile", "test-raster-workflow-online-runner", ""),
            ("scripts/test/raster-image-export-online.py", "preserved_sha256", "omitted"),
            ("scripts/test/raster-workflow-online.py", "report['image_exports']", "omitted_image_phase"),
            ("console/frontend/e2e/online/raster-workflow.spec.js", "auth.principalID", "other"),
            ("scripts/test/raster-workflow-online.py", "spatial_workflow", "incomplete_case"),
            ("business/scripts/online-raster-minio-fixture.py", "verify-mosaic-last", "omitted"),
            ("console/frontend/e2e/online/raster-workflow.spec.js", "evidence.target_name", "omitted"),
            ("scripts/test/raster-workflow-online.py", "validate_analysis", "incomplete_analysis"),
            ("business/scripts/online-raster-minio-fixture.py", "verify-analysis", "omitted_analysis"),
            ("console/frontend/e2e/online/raster-workflow.spec.js", ".workflow-final-result-json", ".omitted-preview"),
        )
        for relative, old, new in self.contract_mutations(faults):
            with self.subTest(relative=relative, fragment=old):
                path = self.repository / relative
                original = path.read_text()
                self.assertIn(old, original)
                path.write_text(original.replace(old, new))
                with self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_raster_workflow_profile(self.repository, registered)
                path.write_text(original)

    @staticmethod
    def manager_source_steps():
        workflow = (SCRIPT.parents[2] / '.github/workflows/online-t4-gates.yml').read_text()
        job = re.search(r'(?ms)^  manager-hosted-t4:\n(.*?)(?=^  [a-z][a-z0-9-]*:\n|\Z)', workflow)[1]
        steps = {}
        for name, body in re.findall(r'(?ms)^      - name: ([^\n]+)\n(.*?)(?=^      - name: |\Z)', job):
            run = re.search(r'(?ms)^        run: \|\n(.*)', body)
            if run:
                steps[name] = textwrap.dedent(run[1])
        return steps

    def test_manager_source_requires_full_sha_before_checkout(self):
        import os
        script = self.manager_source_steps()['Validate requested Manager source commit']
        for source, accepted in (('', False), ('b5f3bcdc9', False), ('A' * 40, False), ('a' * 39, False),
                                 ('a' * 41, False), ('refs/heads/main', False), ('a' * 40 + '\n', False),
                                 ('$(echo unsafe)', False), ('b5f3bcdc9f7e636d195bb01d41b7e7f50c7b0ed5', True)):
            result = subprocess.run(['bash', '-euc', script], env={**os.environ, 'MANAGER_SOURCE_COMMIT': source},
                                    capture_output=True, text=True)
            with self.subTest(source=source):
                self.assertEqual(result.returncode == 0, accepted, result.stderr)

    def test_manager_source_checkout_and_ancestry_reject_drift_and_foreign_commit(self):
        import os
        script = self.manager_source_steps()['Verify Manager source ancestry']
        with tempfile.TemporaryDirectory() as directory:
            def git(*args):
                return subprocess.check_output(['git', *args], cwd=directory, stderr=subprocess.DEVNULL).decode().strip()
            git('init', '--initial-branch=main')
            git('config', 'user.name', 'source-contract'); git('config', 'user.email', 'source-contract@example.invalid')
            git('config', 'maintenance.auto', 'false'); git('config', 'gc.auto', '0')
            git('commit', '--allow-empty', '-m', 'source'); source = git('rev-parse', 'HEAD')
            git('commit', '--allow-empty', '-m', 'dispatch'); dispatch = git('rev-parse', 'HEAD')
            foreign = git('commit-tree', git('rev-parse', 'HEAD^{tree}'), '-m', 'unrelated source')
            for selected, head, planned, accepted in ((source, source, dispatch, True), (dispatch, dispatch, dispatch, True),
                                                       (dispatch, source, dispatch, False), (foreign, foreign, dispatch, False),
                                                       (source, source, foreign, False)):
                git('checkout', '--detach', head)
                result = subprocess.run(['bash', '-euc', script], cwd=directory,
                                        env={**os.environ, 'MANAGER_SOURCE_COMMIT': selected, 'MANAGER_DISPATCH_COMMIT': planned},
                                        capture_output=True, text=True)
                with self.subTest(selected=selected, head=head, dispatch=planned):
                    self.assertEqual(result.returncode == 0, accepted, result.stderr)
                    if accepted:
                        self.assertIn(f'source commit={selected}; dispatch commit={planned}', result.stdout)

    def test_requires_manager_internal_artifact_lineage_fixture_and_browser_suite(self) -> None:
        gate = self.repository / "scripts/test/online-gate.py"
        gate.write_text(
            gate.read_text(encoding="utf-8").replace(
                '"first-suite"', '"manager-internal-artifact-lineage"'
            ),
            encoding="utf-8",
        )
        host = self.repository / "scripts/test/online-host-gate.sh"
        host.write_text(
            host.read_text(encoding="utf-8").replace(
                "  first-suite)\n    START_TARGET=-system\n    ;;\n", ""
            ),
            encoding="utf-8",
        )
        hosted = self.repository / "scripts/test/online-hosted-manager-gate.sh"
        hosted.write_text((SCRIPT.parents[2] / "scripts/test/online-hosted-manager-gate.sh").read_text(), encoding="utf-8")
        workflow = (SCRIPT.parents[2] / ".github/workflows/online-t4-gates.yml").read_text()
        import re
        job = re.search(r"(?ms)^  manager-hosted-t4:\n.*?(?=^  [a-z][a-z0-9-]*:\n|\Z)", workflow).group()
        manager_input = re.search(r"(?ms)^      manager_case:\n.*?(?=^      [a-z_]+:\n)", workflow).group()
        source_input = re.search(r"(?ms)^      manager_source_commit:\n.*?(?=^      [a-z_]+:\n)", workflow).group()
        self.workflow.write_text(self.workflow.read_text().replace('jobs:', manager_input + source_input + 'jobs:', 1).replace("first-suite", "manager-internal-artifact-lineage").replace(
            "if: github.event_name == 'workflow_dispatch'", "if: github.event_name == 'workflow_dispatch' && inputs.suite != 'manager-internal-artifact-lineage'")
            + job, encoding="utf-8")
        fixture = self.repository / "business/scripts/online-manager-minio-fixture.sh"
        fixture.parent.mkdir(parents=True, exist_ok=True)
        for name in ("online-manager-nfs-fixture.sh", "online-content-boundary-fixture.py", "online-metric-postgres-fixture.sh", "online-manager-mysql-fixture.sh"):
            source = SCRIPT.parents[2] / "business/scripts" / name
            (fixture.parent / name).write_text(source.read_text(), encoding="utf-8")
        fixture.write_text(
            "ADDP_ONLINE_HOST --env-file /dev/null business-minio "
            "pdal_las12_format0.las addp_online_preview_fixture.pptx MC_HOST_fixture "
            "dae/model.dae 3ds/model.3ds texture.png format-samples/gbk-quoted.csv format-samples/gbk-quoted.tsv format-samples/format-validation.xlsx format-samples/document.json format-samples/records.json format-samples/features.geojson format-samples/features.json format-samples/trajectory.csv format-samples/trajectory.json format-samples/trajectory.geojson format-samples/vector-exchange/sites.kml format-samples/vector-exchange/sites.gml format-samples/vector-exchange/projected.topojson index-source-versions/source.csv index-source-versions/source.tsv index-csv-change index-tsv-restore index source restoration refused unexpected bytes\n",
            encoding="utf-8",
        )
        owner = self.repository / "scripts/test/manager-internal-artifact-lineage-online.py"
        owner.write_text(
            "addp.lineage-facts/v1 /api/v1/meta/scan/run/manual "
            "/api/v1/monitor/executions/by-execution-id/ "
            "addp-infra://object/manager/tenant_ /api/v1/manager/point_cloud_copc/ "
            "/api/v1/manager/quick-view/capability /api/v1/manager/quick-view/actions "
            "/api/v1/manager/tasks/{PPTX_TASK_TYPE}/ "
            '"cache_reused": True model_3d_glb_generation /api/v1/manager/model_3d_glb/ '
            'MODEL_FORMATS MESH_SOURCE_FACTS FBX_BASIC_SOURCE prepare_basic_fbx_source fbx_basic_preview verify_mesh_source validate_model_bundle download_bundle validate_model_glb cleanup_managed_artifact generate_raster_cog raster_to_cog raster_physical DELIMITED_SHA256 delimited_sources WORKBOOK_SHA256 WORKBOOK_SHEETS workbook_source STRUCTURED_JSON_SOURCES structured_json_sources TRAJECTORY_SOURCES trajectory_sources VECTOR_EXCHANGE_SOURCES vector_exchange_sources addp.manager-internal-artifact-lineage/v15 "header_mode" "tested_has_header": False first_record_verified ordinary_refresh_preserved verify_content_boundaries boundaries = verify_content_boundaries boundaries += verify_content_boundaries content-boundaries.json ADDP_ONLINE_MANAGER_NFS_ENGINE_ID addp.content-boundaries/v2 directory-convergence refs-convergence "removed_components" "preserved_initial_items" force=not converging versions = verify_index_source_versions index-source-versions.json addp.index-source-versions/v2 storage in ("nfs", "minio") verify_manager_execution_events addp.manager-execution-events/v1 manager-execution-events.json\n',
            encoding="utf-8",
        )
        browser = self.repository / "console/frontend/e2e/online/manager-internal-artifact-lineage.spec.js"
        browser.parent.mkdir(parents=True, exist_ok=True)
        browser.write_text(
            ".execution-lineage__group .execution-lineage__resource-action "
            "平台内部产物|Platform-internal artifact platform_internal_outputs "
            ".pptx-preview .pdf-preview pptx_page_after_engine_refresh pptx_generation_requests "
            ".model-preview model_loaded content_loaded .raster-tiff-quick-view raster_generation_requests range_loaded map_loaded "
            "ADDP_ONLINE_MANAGER_BROWSER_PHASE generation-entry cached-preview generation_entry_visible source_model_loaded verifyBasicColoredFBX basic_preview_source basic_preview: basicPreviewProof vertex_colors_verified model-preview-support.js "
            "model_generation_requests anonymous_refresh_401 failed_business_responses "
            "addp.manager-internal-artifact-lineage-browser/v15 header_mode: applyHeaderMode(false) verifyHeaderlessPage(20, 6) applyHeaderMode(true) ADDP_ONLINE_MANAGER_DELIMITED_JSON "
            "verifyDelimitedTable delimited_tables encoding_request_verified download_sha256 ADDP_ONLINE_MANAGER_WORKBOOK_JSON verifyWorkbook .container-preview workbook: workbookEvidence unknown_total_verified refresh_preserved_page refresh_preserved_empty_sheet ADDP_ONLINE_MANAGER_STRUCTURED_JSON verifyStructuredJSON structured_json: structuredEvidence content_verified table_verified geometry_verified source_crs source_srid ADDP_ONLINE_MANAGER_TRAJECTORIES_JSON verifyTrajectoryRange trajectories: trajectoryEvidence ADDP_ONLINE_MANAGER_VECTOR_EXCHANGE_JSON verifyVectorExchange vector_exchange: vectorEvidence layer_proofs temporary_reset_verified\n",
            encoding="utf-8",
        )
        config = self.repository / "console/frontend/playwright.online.config.js"
        config.write_text("--use-gl=angle --use-angle=swiftshader-webgl --enable-unsafe-swiftshader\n", encoding="utf-8")
        for relative in ('business/scripts/online-raster-minio-fixture.py','engines/geopython-workflow/test_online_raster_fixture.py'):
            target=self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            target.write_text((SCRIPT.parents[2]/relative).read_text())
        img_owner = self.repository / 'scripts/test/manager-img-online.py'
        img_browser = browser.with_name('manager-img.spec.js')
        for target in (img_owner, img_browser, img_owner.with_name('manager-img-online_test.py'),
                       img_browser.with_name('manager-tiff-composition.spec.js'),
                       self.repository / 'manager/frontend/e2e/raster-composition-support.js'):
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text((SCRIPT.parents[2] / target.relative_to(self.repository)).read_text())
        kml_owner = owner.with_name('manager-kml-export-online.py')
        kml_browser = browser.with_name('manager-kml-export.spec.js')
        for target in (kml_owner, kml_owner.with_name('manager-kml-export-online_test.py'), kml_browser,
                       kml_owner.with_name('manager-filegdb-export-online.py')):
            target.write_text((SCRIPT.parents[2] / target.relative_to(self.repository)).read_text())
        owner.write_text(owner.read_text() + "\nif case == 'kml-export':\nmanager-kml-export-online\nif case in {'filegdb-export', 'filegdb-mysql-export'}:\nmanager-filegdb-export-online\n")
        owner.write_text(owner.read_text() + "\nfor source_format in ('img', 'jpeg2000', 'grd', 'tiff'):\n" + '\nimg_scene.run(repository, environment, sys.modules[__name__], source_format=source_format)\n')
        owner.write_text(owner.read_text() + '\ndef manager_case(\ndef run_full_case(\ndef run_raster_media_scenes(\ndef run_native_raster_media_case(\nmanager-native-raster-media.json addp.manager-native-raster-media/v2\ncase = manager_case(os.environ)\nif case == "native-raster-media":\n')
        make = self.repository / 'Makefile'
        make.write_text((make.read_text() if make.exists() else '') + '\ntest-manager-online-runner:\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-img.spec.js\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-tiff-composition.spec.js\n\t@python3 -m unittest scripts/test/manager-img-online_test.py\n')
        make.write_text(make.read_text() + '\t@node --check --input-type=module < console/frontend/e2e/online/manager-kml-export.spec.js\n\t@python3 -m unittest scripts/test/manager-kml-export-online_test.py scripts/test/manager-filegdb-export-online_test.py\n')
        for relative in ('scripts/test/manager-orc-online.py','scripts/test/manager-orc-online_test.py',
                         'business/scripts/online-orc-fixture.py','console/frontend/e2e/online/manager-orc.spec.js'):
            target=self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            target.write_text((SCRIPT.parents[2]/relative).read_text())
        owner.write_text(owner.read_text()+"\nif case == 'native-table-orc':\nmanager-orc-online\n")
        make.write_text(make.read_text()+'\t@node --check --input-type=module < console/frontend/e2e/online/manager-orc.spec.js\n\t@python3 -m unittest scripts/test/manager-orc-online_test.py\n')
        for relative in ('scripts/test/manager-filegdb-online.py', 'scripts/test/manager-filegdb-online_test.py',
                         'scripts/test/manager-filegdb-physical.py', 'console/frontend/e2e/online/manager-filegdb.spec.js'):
            target = self.repository / relative
            target.write_text((SCRIPT.parents[2] / relative).read_text())
        owner.write_text(owner.read_text()+"\nif case == 'filegdb-authorization':\nmanager-filegdb-online\n")
        make.write_text(make.read_text()+'\t@python3 -m unittest scripts/test/manager-filegdb-online_test.py\n')
        make.write_text(make.read_text()+'\t@node --check --input-type=module < console/frontend/e2e/online/manager-filegdb.spec.js\n')
        netcdf = self.repository / 'scripts/test/manager-netcdf-online.py'
        for relative in ('scripts/test/manager-netcdf-online.py', 'scripts/test/manager-netcdf-online_test.py',
                         'business/scripts/online-netcdf-fixture.py', 'console/frontend/e2e/online/manager-netcdf.spec.js'):
            target=self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            target.write_text((SCRIPT.parents[2]/relative).read_text(),encoding='utf-8')
        owner.write_text(owner.read_text()+"\nif case == 'native-netcdf':\nmanager-netcdf-online\n")
        make.write_text(make.read_text()+'\t@python3 -m unittest scripts/test/manager-netcdf-online_test.py\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-netcdf.spec.js\n')
        for relative in ('scripts/test/manager-envi-online.py','scripts/test/manager-envi-online_test.py','business/scripts/online-envi-fixture.py','engines/geopython-workflow/test_online_envi_fixture.py','console/frontend/e2e/online/manager-minio-root-workspace.spec.js','system/backend/cmd/online-test-fixture/main.go'):
            target=self.repository/relative
            target.parent.mkdir(parents=True,exist_ok=True)
            target.write_text((SCRIPT.parents[2]/relative).read_text())
        owner.write_text(owner.read_text()+"\nif case == 'native-envi':\nmanager-envi-online\n")
        make.write_text(make.read_text()+'\t@python3 -m unittest scripts/test/manager-envi-online_test.py\n\t@echo test_online_envi_fixture.py\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-minio-root-workspace.spec.js\n')
        for relative in ('scripts/test/manager-grib-online.py','scripts/test/manager-grib-online_test.py',
                         'business/scripts/online-grib-fixture.py','console/frontend/e2e/online/manager-grib.spec.js',
                         'engines/geopython-workflow/test_online_grib_fixture.py'):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True)
            target.write_text((SCRIPT.parents[2]/relative).read_text())
        owner.write_text(owner.read_text()+"\nif case == 'native-grib':\nmanager-grib-online\n")
        make.write_text(make.read_text()+'\t@python3 -m unittest scripts/test/manager-grib-online_test.py\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-grib.spec.js\n\t@echo test_online_grib_fixture.py\n')
        for relative in ('scripts/test/manager-avro-online.py', 'scripts/test/manager-avro-online_test.py',
                         'business/scripts/online-avro-fixture.py', 'scripts/test/online-table-fixture-support.py',
                         'console/frontend/e2e/online/manager-avro.spec.js',
                         'engines/geopython-workflow/test_online_avro_fixture.py'):
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text((SCRIPT.parents[2] / relative).read_text())
        owner.write_text(owner.read_text() + "\nif case == 'native-table-avro':\nmanager-avro-online\n")
        make.write_text(make.read_text() + '\t@python3 -m unittest scripts/test/manager-avro-online_test.py\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-avro.spec.js\n')
        for relative in ('scripts/test/manager-upload-initial-online.py', 'scripts/test/manager-upload-initial-online_test.py'):
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text((SCRIPT.parents[2] / relative).read_text())
        owner.write_text(owner.read_text() + "\nif case == 'nfs-upload-initial':\nmanager-upload-initial-online\n")
        owner.write_text(owner.read_text() + "\nif case == 'minio-node-rescan':\nminio-node-rescan.json verify_search\n")
        owner.write_text(owner.read_text() + "\nif case == 'nfs-tiff-metadata-grant':\nscripts.test.manager-tiff-metadata-grant-online\n")
        owner.with_name('manager-tiff-metadata-grant-online.py').touch()
        make.write_text(make.read_text().replace('test-manager-online-runner:\n', 'test-manager-online-runner: test-manager-tiff-metadata-grant-runner\n'))
        make.write_text(make.read_text() + '\t@python3 -m unittest scripts/test/manager-upload-initial-online_test.py\n')
        for relative in ('scripts/test/manager-delimited-online.py', 'scripts/test/manager-delimited-online_test.py',
                         'business/scripts/online-delimited-fixture.py', 'console/frontend/e2e/online/manager-delimited.spec.js'):
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text((SCRIPT.parents[2] / relative).read_text())
        owner.write_text(owner.read_text() + "\nif case == 'delimited-read-settings':\nmanager-delimited-online\n")
        make.write_text(make.read_text() + '\t@python3 -m unittest scripts/test/manager-delimited-online_test.py\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-delimited.spec.js\n')
        make.write_text(make.read_text() + '\ntest-geopython-workflow:\n\t@echo test_online_avro_fixture.py\n')
        for relative in ('scripts/test/manager-feather-online.py','scripts/test/manager-feather-online_test.py',
                         'business/scripts/online-feather-fixture.py','console/frontend/e2e/online/manager-feather.spec.js',
                         'engines/geopython-workflow/test_online_feather_fixture.py'):
            target=self.repository/relative;target.parent.mkdir(parents=True,exist_ok=True)
            target.write_text((SCRIPT.parents[2]/relative).read_text())
        owner.write_text(owner.read_text()+"\nif case == 'native-table-feather':\nmanager-feather-online\n")
        make.write_text(make.read_text().replace('\ntest-geopython-workflow:', '\n\t@python3 -m unittest scripts/test/manager-feather-online_test.py\n\t@node --check --input-type=module < console/frontend/e2e/online/manager-feather.spec.js\n\ntest-geopython-workflow:'))
        make.write_text(make.read_text().replace('@echo test_online_avro_fixture.py', '@echo test_online_avro_fixture.py test_online_feather_fixture.py'))
        make.write_text(make.read_text() + '\ntest-manager-tiff-metadata-grant-runner:\n\t@python3 -m unittest scripts/test/manager-tiff-metadata-grant-online_test.py\ntest-execution-online-ci-runner: test-manager-tiff-metadata-grant-runner\n')
        CHECK.check_registration(self.repository)
        for file, fragment, reason in (
            (self.workflow, '      manager_source_commit:\n', 'Manager fixed source'),
            (self.workflow, 'ref: ${{ inputs.manager_source_commit }}', 'Manager fixed source'),
            (self.workflow, '[[ ! "$MANAGER_SOURCE_COMMIT" =~ ^[0-9a-f]{40}$ ]]', 'Manager fixed source'),
            (self.workflow, '[ "$(git rev-parse HEAD)" = "$MANAGER_SOURCE_COMMIT" ]', 'Manager fixed source'),
            (self.workflow, 'git merge-base --is-ancestor "$MANAGER_SOURCE_COMMIT" "$MANAGER_DISPATCH_COMMIT"', 'Manager fixed source'),
            (self.repository/'scripts/test/manager-feather-online.py', 'validate_content', 'Feather'),
            (self.repository/'console/frontend/e2e/online/manager-feather.spec.js', 'original_button_download_verified: true', 'Feather'),
            (self.repository/'console/frontend/e2e/online/manager-feather.spec.js', 'original_download_unavailable_verified: true', 'Feather'),
            (self.repository/'scripts/test/manager-delimited-online.py', 'validate_page', 'delimited'),
            (self.repository/'console/frontend/e2e/online/manager-delimited.spec.js', 'header_mode_verified: true', 'delimited'),
            (self.repository/'scripts/test/manager-avro-online.py', 'validate_page', 'Avro'),
            (self.repository/'console/frontend/e2e/online/manager-avro.spec.js', 'page_button_verified: true', 'Avro'),
            (self.repository/'scripts/test/manager-grib-online.py','source_drift_denied','GRIB'),
            (owner, "if case == 'filegdb-authorization':", 'NFS FileGDB'),
            (make, 'console/frontend/e2e/online/manager-filegdb.spec.js', 'NFS FileGDB'),
            (hosted, 'src=$nfs_read_mount,dst=$nfs_root,readonly', 'NFS FileGDB'),
            (netcdf, 'source_drift_denied', 'NetCDF'),
            (netcdf, 'ExactFileMetadataGrants', 'NetCDF'),
            (netcdf, 'validate_structural_metadata', 'NetCDF'),
            (self.repository/'scripts/test/manager-envi-online.py','validate_content_metadata','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','metadata_details_hidden','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','verify_minio_root_workspace','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','ADDP_MINIO_WORKSPACE_JOURNAL','ENVI'),
            (self.repository/'console/frontend/e2e/online/manager-minio-root-workspace.spec.js','root_single_recursive_scope','ENVI workspace'),
            (self.repository/'console/frontend/e2e/online/manager-minio-root-workspace.spec.js','renameSync','ENVI workspace'),
            (self.repository/'console/frontend/e2e/online/manager-minio-root-workspace.spec.js','source-grant-revoke-confirm','ENVI workspace'),
            (self.repository/'system/backend/cmd/online-test-fixture/main.go','ADDP_ONLINE_MANAGER_AUTHORIZER_PASSWORD','ENVI workspace'),
            (self.repository/'scripts/test/manager-envi-online.py','verify_minio_engine_root','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','root_grant_covers_future_bucket_item','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','root_buckets_removed','ENVI'),
            (self.repository/'business/scripts/online-envi-fixture.py','root-future-create','ENVI root'),
            (self.repository/'business/scripts/online-envi-fixture.py','unowned object in root bucket; refusing deletion','ENVI root'),
            (self.repository/'scripts/test/manager-envi-online.py','verify_minio_node_scope','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','nonrecursive_future_and_sibling_isolation','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','future_objects_removed','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','initializer_permissions_verified','ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py',"owner.wait_for_meta_scan(issuer,engine,time.monotonic()+timeout,scope=",'ENVI'),
            (self.repository/'scripts/test/manager-envi-online.py','source_scans','ENVI'),
            (img_browser,'enviContentMetadata','ENVI'),
            (hosted, 'manager-case.json', 'acceptance case'),
            (hosted, 'full|native-raster-media|native-table-orc|native-table-avro|native-table-feather|delimited-read-settings|native-netcdf|native-grib|native-envi|kml-export|filegdb-export|filegdb-mysql-export|filegdb-authorization|nfs-upload-initial|minio-node-rescan|nfs-tiff-metadata-grant)', 'acceptance case'),
            (owner, "if case == 'nfs-tiff-metadata-grant':", 'TIFF metadata Grant'),
            (owner, 'minio-node-rescan.json', 'MinIO rescan'),
            (kml_owner, 'source_unchanged=True', 'KML export'),
            (kml_browser, 'actual_button_download: true', 'KML export'),
            (self.workflow, 'ADDP_ONLINE_MANAGER_CASE: ${{ inputs.manager_case }}', 'acceptance case'),
            (owner, 'def run_full_case(', 'acceptance case'),
            (owner, 'addp.manager-native-raster-media/v2', 'acceptance case'),
            (img_owner, 'cleanup_managed_artifact', 'IMG Hosted subscene'),
            (img_owner, 'JPEG2000_SOURCES', 'IMG Hosted subscene'),
            (img_owner, 'GRD_SOURCES', 'IMG Hosted subscene'),
            (img_owner, 'grid_facts', 'IMG Hosted subscene'),
            (img_browser, 'modelPixels', 'IMG Hosted subscene'),
            (img_browser, 'source_image_absent', 'IMG Hosted subscene'),
            (img_browser, 'matchesSourcePreviewResponse', 'IMG Hosted subscene'),
            (img_browser, 'source_preview_verified', 'IMG Hosted subscene'),
            (img_browser, 'unsupported_message_visible', 'IMG Hosted subscene'),
            (img_browser, 'addp.manager-raster-media-browser/v4', 'IMG Hosted subscene'),
            (img_owner, 'validate_tiff_physical', 'TIFF COG'),
            (img_owner, 'refresh_tiff', 'TIFF COG'),
            (img_browser, 'refreshed_metadata_verified', 'TIFF COG'),
            (self.repository/'business/scripts/online-raster-minio-fixture.py', 'def manager_tiff_facts', 'TIFF COG'),
            (self.repository/'engines/geopython-workflow/test_online_raster_fixture.py', 'test_manager_tiff_rejects_semantic_tampering_even_with_rewritten_receipt', 'TIFF COG'),
            (owner, 'img_scene.run(repository, environment, sys.modules[__name__], source_format=source_format)', 'IMG Hosted subscene'),
            (hosted, "start_online_model3d_runtime", "Hosted profile"),
            (hosted, "bash business/scripts/online-manager-nfs-fixture.sh start", "Hosted profile"),
            (hosted, "bash business/scripts/online-manager-nfs-fixture.sh stop", "Hosted profile"),
            (owner, "validate_model_bundle", "owner contract"),
            (owner, "download_bundle", "owner contract"),
            (owner, "verify_content_boundaries", "owner contract"),
            (owner, "boundaries += verify_content_boundaries", "owner contract"),
            (owner, "content-boundaries.json", "owner contract"),
            (owner, "versions = verify_index_source_versions", "owner contract"),
            (owner, "index-source-versions.json", "owner contract"),
            (owner, "directory-convergence", "owner contract"),
            (owner, "refs-convergence", "owner contract"),
            (owner, "force=not converging", "owner contract"),
            (owner, '"removed_components"', "owner contract"),
            (fixture.with_name("online-content-boundary-fixture.py"), "directory-convergence", "fixture contract"),
            (fixture.with_name("online-content-boundary-fixture.py"), "refs-convergence", "fixture contract"),
            (fixture, "texture.png", "fixture contract"),
            (fixture, "format-samples/gbk-quoted.csv", "fixture contract"),
            (fixture, "format-samples/gbk-quoted.tsv", "fixture contract"),
            (fixture, "format-samples/format-validation.xlsx", "fixture contract"),
            (fixture, "format-samples/document.json", "fixture contract"),
            (fixture, "format-samples/records.json", "fixture contract"),
            (fixture, "format-samples/features.geojson", "fixture contract"),
            (fixture, "format-samples/features.json", "fixture contract"),
            (fixture, "format-samples/trajectory.csv", "fixture contract"),
            (fixture, "format-samples/trajectory.json", "fixture contract"),
            (fixture, "format-samples/trajectory.geojson", "fixture contract"),

            (config, "--enable-unsafe-swiftshader", "software WebGL"),
            (owner, "validate_model_glb", "owner contract"),
            (owner, "DELIMITED_SHA256", "owner contract"),
            (owner, "delimited_sources", "owner contract"),
            (owner, "WORKBOOK_SHA256", "owner contract"),
            (owner, "WORKBOOK_SHEETS", "owner contract"),
            (owner, "workbook_source", "owner contract"),
            (owner, "STRUCTURED_JSON_SOURCES", "owner contract"),
            (owner, "structured_json_sources", "owner contract"),
            (owner, "VECTOR_EXCHANGE_SOURCES", "owner contract"),
            (owner, "vector_exchange_sources", "owner contract"),
            (browser, "verifyVectorExchange", "browser contract"),
            (browser, "ADDP_ONLINE_MANAGER_VECTOR_EXCHANGE_JSON", "browser contract"),
            (browser, "layer_proofs", "browser contract"),
            (browser, "temporary_reset_verified", "browser contract"),
            (fixture, "format-samples/vector-exchange/sites.kml", "fixture contract"),
            (fixture, "format-samples/vector-exchange/sites.gml", "fixture contract"),
            (fixture, "format-samples/vector-exchange/projected.topojson", "fixture contract"),
            (owner, "TRAJECTORY_SOURCES", "owner contract"),
            (owner, "trajectory_sources", "owner contract"),
            (owner, "FBX_BASIC_SOURCE", "owner contract"),
            (owner, "prepare_basic_fbx_source", "owner contract"),
            (owner, "fbx_basic_preview", "owner contract"),
            (owner, "addp.manager-internal-artifact-lineage/v15", "owner contract"),
            (owner, '"header_mode"', "owner contract"),
            (owner, '"tested_has_header": False', "owner contract"),
            (owner, "first_record_verified", "owner contract"),
            (owner, "ordinary_refresh_preserved", "owner contract"),
            (owner, "addp.index-source-versions/v2", "owner contract"),
            (owner, 'storage in ("nfs", "minio")', "owner contract"),
            (owner, "verify_manager_execution_events", "owner contract"),
            (owner, "addp.manager-execution-events/v1", "owner contract"),
            (owner, "manager-execution-events.json", "owner contract"),
            (fixture, "index-csv-change", "fixture contract"),
            (fixture, "index-tsv-restore", "fixture contract"),
            (fixture, "index-source-versions/source.csv", "fixture contract"),
            (fixture, "index source restoration refused unexpected bytes", "fixture contract"),
            (browser, "verifyBasicColoredFBX", "browser contract"),
            (browser, "basic_preview_source", "browser contract"),
            (browser, "vertex_colors_verified", "browser contract"),
            (browser, "model-preview-support.js", "browser contract"),
            (browser, ".model-preview", "browser contract"),
            (browser, "addp.manager-internal-artifact-lineage-browser/v15", "browser contract"),
            (browser, "header_mode:", "browser contract"),
            (browser, "applyHeaderMode(false)", "browser contract"),
            (browser, "verifyHeaderlessPage(20, 6)", "browser contract"),
            (browser, "applyHeaderMode(true)", "browser contract"),
            (browser, "ADDP_ONLINE_MANAGER_BROWSER_PHASE", "browser contract"),
            (browser, "ADDP_ONLINE_MANAGER_DELIMITED_JSON", "browser contract"),
            (browser, "verifyDelimitedTable", "browser contract"),
            (browser, "delimited_tables", "browser contract"),
            (browser, "ADDP_ONLINE_MANAGER_WORKBOOK_JSON", "browser contract"),
            (browser, "verifyWorkbook", "browser contract"),
            (browser, ".container-preview", "browser contract"),
            (browser, "workbook: workbookEvidence", "browser contract"),
            (browser, "ADDP_ONLINE_MANAGER_STRUCTURED_JSON", "browser contract"),
            (browser, "verifyStructuredJSON", "browser contract"),
            (browser, "structured_json: structuredEvidence", "browser contract"),
            (browser, "ADDP_ONLINE_MANAGER_TRAJECTORIES_JSON", "browser contract"),
            (browser, "verifyTrajectoryRange", "browser contract"),
            (browser, "trajectories: trajectoryEvidence", "browser contract"),
            (browser, "content_verified", "browser contract"),
            (browser, "table_verified", "browser contract"),
            (browser, "geometry_verified", "browser contract"),
            (browser, "source_crs", "browser contract"),
            (browser, "source_srid", "browser contract"),
            (browser, "unknown_total_verified", "browser contract"),
            (browser, "refresh_preserved_page", "browser contract"),
            (browser, "refresh_preserved_empty_sheet", "browser contract"),
            (browser, "encoding_request_verified", "browser contract"),
            (browser, "download_sha256", "browser contract"),
            (browser, "generation-entry", "browser contract"),
            (browser, "cached-preview", "browser contract"),
            (browser, "anonymous_refresh_401", "browser contract"),
            (browser, "failed_business_responses", "browser contract"),
        ):
            with self.subTest(fragment=fragment):
                original = file.read_text(encoding="utf-8")
                file.write_text(original.replace(fragment, ""), encoding="utf-8")
                with self.assertRaisesRegex(CHECK.RegistrationError, reason):
                    CHECK.check_registration(self.repository)
                file.write_text(original, encoding="utf-8")
        for file, version, reason in (
            (owner, "addp.manager-internal-artifact-lineage/v15", "owner contract"),
            (browser, "addp.manager-internal-artifact-lineage-browser/v15", "browser contract"),
        ):
            with self.subTest(legacy_version=version):
                original = file.read_text(encoding="utf-8")
                file.write_text(original.replace(version, version.replace("/v15", "/v14")), encoding="utf-8")
                with self.assertRaisesRegex(CHECK.RegistrationError, reason):
                    CHECK.check_registration(self.repository)
                file.write_text(original, encoding="utf-8")
        mysql_source = self.repository / 'business/scripts/online-manager-mysql-fixture.sh'
        original_mysql = mysql_source.read_text()
        mysql_source.unlink()
        with self.assertRaisesRegex(CHECK.RegistrationError, 'MySQL FileGDB'):
            CHECK.check_registration(self.repository)
        mysql_source.write_text(original_mysql)
        browser.unlink()
        with self.assertRaisesRegex(CHECK.RegistrationError, "requires"):
            CHECK.check_registration(self.repository)

    def test_requires_manager_hybrid_search_fixture_and_owner_suite(self) -> None:
        gate = self.repository / "scripts/test/online-gate.py"
        gate.write_text(
            gate.read_text(encoding="utf-8").replace(
                '"first-suite"', '"manager-hybrid-search"'
            ),
            encoding="utf-8",
        )
        host = self.repository / "scripts/test/online-host-gate.sh"
        host.write_text(
            host.read_text(encoding="utf-8").replace(
                "first-suite)\n    START_TARGET=-system",
                "manager-hybrid-search)\n    START_TARGET=-all",
            )
            + "\nSYSTEM_URL GATEWAY_URL META_URL MANAGER_URL INFERENCE_URL\n"
            + "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN ADDP_ONLINE_TEST_TENANT_ID\n"
            + "ADDP_ONLINE_MANAGER_MINIO_ENGINE_ID ADDP_ONLINE_MANAGER_MINIO_PORT "
            + "ADDP_ONLINE_MANAGER_MINIO_ACCESS_KEY ADDP_ONLINE_MANAGER_MINIO_SECRET_KEY "
            + "ADDP_ONLINE_MANAGER_MINIO_BUCKET "
            + "ADDP_ONLINE_MANAGER_MINIO_HYBRID_SEARCH_IMAGE_OBJECT "
            + "ADDP_ONLINE_MANAGER_EMBEDDING_MODEL_PROFILE_ID\n"
            + "bash business/scripts/online-manager-minio-fixture.sh start\n"
            + "bash business/scripts/online-manager-minio-fixture.sh stop\n"
            + 'bash scripts/dev/start.sh "$START_TARGET"\n',
            encoding="utf-8",
        )
        self.workflow.write_text(
            self.workflow.read_text(encoding="utf-8").replace(
                "first-suite", "manager-hybrid-search"
            ),
            encoding="utf-8",
        )
        fixture = self.repository / "business/scripts/online-manager-minio-fixture.sh"
        fixture.parent.mkdir(parents=True, exist_ok=True)
        fixture.write_text(
            "ADDP_ONLINE_HOST --env-file /dev/null business-minio Autocop_4X3.jpg "
            "ADDP_ONLINE_MANAGER_MINIO_HYBRID_SEARCH_IMAGE_OBJECT MC_HOST_fixture\n",
            encoding="utf-8",
        )
        owner = self.repository / "scripts/test/manager-hybrid-search-online.py"
        owner.write_text(
            "/api/v1/meta/scan/run/manual /api/v1/manager/embedding_executions "
            "/api/v1/manager/embeddings? /api/v1/manager/search? "
            "expected_methods: list[str] "
            '["keyword", "vector"] ["vector"] vector_hits '
            '"residual_resources": -1\n',
            encoding="utf-8",
        )

        CHECK.check_registration(self.repository)
        owner.unlink()
        with self.assertRaisesRegex(CHECK.RegistrationError, "requires"):
            CHECK.check_registration(self.repository)

    def test_requires_oceanbase_consumer_flow_owner_contract(self) -> None:
        for relative in ("scripts/test/online-hosted-oceanbase-gate.sh", "business/scripts/online-oceanbase-consumer-fixture.sh"):
            path = self.repository / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text((Path(__file__).parents[2] / relative).read_text())
        support = self.repository / "scripts/test/security-transfer-protection-online.py"
        support.write_text(
            "/api/v1/meta/scan/run/manual\n/api/v1/manager/preview\n",
            encoding="utf-8",
        )
        owner = self.repository / "scripts/test/relational-consumer-flow-online.py"
        owner.write_text(
            '"verification_owner": "deployment_profile"\n'
            '"type": "watermark"\n"start": "committed"\n'
            '"end": "execution_upper_bound"\n"apply_mode": "upsert"\n'
            '"manager.data_item.read"\n'
            "/api/v1/develop/executions\n/api/query/\nadvance_fixture(profile)\n"
            '"empty_resume"\ncleanup_tasks(client, task_ids)\n'
            'cleanup_service(client, service_id)\n"residual_resources": 0\n',
            encoding="utf-8",
        )
        for relative in (
            "scripts/test/online-oceanbase-consumer-fixture_test.py",
            "scripts/test/relational-consumer-flow-online_test.py",
        ):
            (self.repository / relative).write_text("fixture\n", encoding="utf-8")

        CHECK.validate_oceanbase_consumer_flow_profile(
            self.repository, {"oceanbase-consumer-flow"}
        )
        support_text = support.read_text(encoding="utf-8")
        support.write_text(
            support_text.replace("/api/v1/manager/preview", ""),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "manager/preview"):
            CHECK.validate_oceanbase_consumer_flow_profile(
                self.repository, {"oceanbase-consumer-flow"}
            )
        support.write_text(support_text, encoding="utf-8")
        owner.write_text(
            owner.read_text(encoding="utf-8").replace("advance_fixture(profile)", ""),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "advance_fixture"):
            CHECK.validate_oceanbase_consumer_flow_profile(
                self.repository, {"oceanbase-consumer-flow"}
            )

    def test_requires_tidb_consumer_flow_owner_and_digest_contract(self) -> None:
        host = self.repository / "scripts/test/online-hosted-tidb-gate.sh"
        host.write_text((Path(__file__).parents[2] / "scripts/test/online-hosted-tidb-gate.sh").read_text())
        fixture = self.repository / "business/scripts/online-tidb-consumer-fixture.sh"
        fixture.parent.mkdir(parents=True, exist_ok=True)
        fixture.write_text(
            "ADDP_ONLINE_HOST docker-compose.tidb-t2.yml addp-online-tidb-consumer "
            "addp_online_consumer_source addp_online_consumer_target "
            "start|advance|stop|status reset_fixture "
            "down --volumes --remove-orphans assert_zero_residue\n",
            encoding="utf-8",
        )
        compose = self.repository / "scripts/test/docker-compose.tidb-t2.yml"
        compose.write_text(
            "services:\n"
            "  tidb-pd:\n"
            "    image: pingcap/pd:v8.5.8@sha256:" + "a" * 64 + "\n"
            "  tidb-tikv:\n"
            "    image: pingcap/tikv:v8.5.8@sha256:" + "b" * 64 + "\n"
            "    ulimits:\n"
            "      nofile:\n"
            "        soft: 1000000\n"
            "        hard: 1000000\n"
            "  tidb:\n"
            "    image: pingcap/tidb:v8.5.8@sha256:" + "c" * 64 + "\n",
            encoding="utf-8",
        )
        owner = self.repository / "scripts/test/relational-consumer-flow-online.py"
        owner.write_text(
            '"tidb": ConsumerProfile(\n'
            'namespace_kind="database"\nitem_code_prefix="TIDB"\n'
            'identifier_quote="`"\n'
            'fixture_script="business/scripts/online-tidb-consumer-fixture.sh"\n'
            '"verification_owner": "deployment_profile"\n'
            '"schema_version": "addp.relational-consumer-flow-online/v1"\n'
            '"residual_resources": 0\n',
            encoding="utf-8",
        )
        for relative in (
            "scripts/test/online-tidb-consumer-fixture_test.py",
            "scripts/test/relational-consumer-flow-online_test.py",
        ):
            (self.repository / relative).write_text("fixture\n", encoding="utf-8")

        CHECK.validate_tidb_consumer_flow_profile(
            self.repository, {"tidb-consumer-flow"}
        )
        compose_text = compose.read_text(encoding="utf-8")
        compose.write_text(
            compose_text.replace("hard: 1000000", "hard: 65536"),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "nofile"):
            CHECK.validate_tidb_consumer_flow_profile(
                self.repository, {"tidb-consumer-flow"}
            )
        compose.write_text(compose_text, encoding="utf-8")
        compose.write_text(
            compose.read_text(encoding="utf-8").replace(
                "pingcap/tidb:v8.5.8@sha256:" + "c" * 64,
                "pingcap/tidb:v8.5.8",
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "pin pingcap/tidb"):
            CHECK.validate_tidb_consumer_flow_profile(
                self.repository, {"tidb-consumer-flow"}
            )

    def test_requires_opengauss_hosted_owner_and_identity_contracts(self) -> None:
        shared = self.repository / "scripts/utils/hosted-online.sh"
        shared.parent.mkdir(parents=True, exist_ok=True)
        shared.write_text("# shared test lifecycle\n", encoding="utf-8")
        hosted = self.repository / "scripts/test/online-hosted-opengauss-gate.sh"
        hosted.write_text(
            'source "$ROOT_DIR/scripts/utils/hosted-online.sh"\n'
            "# ADDP_ONLINE_SUITES=opengauss-consumer-flow\n"
            "# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64\n"
            "GITHUB_ACTIONS RUNNER_OS Linux x86_64 POSTGRES_DB=addp_online\n"
            "ADDP_ONLINE_SECRET_DIR go run ./cmd/online-test-fixture\n"
            "ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN\n"
            "opengauss-official-media.sh refusing to reuse existing image\n"
            "bash business/scripts/online-opengauss-consumer-fixture.sh start\n"
            "python3 scripts/test/online-engine-registration.py\n"
            '--descriptor "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE"\n'
            "hosted_start_native_modules -security -manager -develop -service -transfer\n"
            "--wait-protection-owners manager,develop,service,transfer\n"
            "unset ADDP_TEST_OPENGAUSS_DSN\n"
            "python3 scripts/test/relational-consumer-flow-online.py --initialize-source-read\n"
            "unset ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN\n"
            'make test-online "ONLINE_SUITE=$ONLINE_SUITE"\n'
            "bash scripts/dev/stop.sh\n"
            "bash scripts/infra/down.sh --volumes --force\n",
            encoding="utf-8",
        )
        fixture = self.repository / "business/scripts/online-opengauss-consumer-fixture.sh"
        fixture.parent.mkdir(parents=True, exist_ok=True)
        fixture.write_text(
            "opengauss_ensure_official_image x86_64 refusing to reuse existing image addp-opengauss-online-disposable "
            "addp_opengauss_online addp_online_consumer_source addp_online_consumer_target "
            "MERGE INTO container_exists start|advance|stop|status ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE "
            '"engine_type": "opengauss"\n',
            encoding="utf-8",
        )
        postgres_dockerfile = self.repository / "scripts/infra/Dockerfile.postgres"
        postgres_dockerfile.parent.mkdir(parents=True, exist_ok=True)
        postgres_dockerfile.write_text("FROM postgres:15\n", encoding="utf-8")
        (self.repository / "scripts/infra/up.sh").write_text(
            "BUILD_REPOSITORY_POSTGRES_IMAGE=true\n"
            "docker build --file scripts/infra/Dockerfile.postgres \\\n"
            '  --tag "$POSTGRES_IMAGE" scripts/infra\n',
            encoding="utf-8",
        )
        registration = self.repository / "scripts/test/online-engine-registration.py"
        registration.write_text(
            '/api/v1/system/engines\ntest_result.get("success") is not True\n'
            "ADDP_ONLINE_CONSUMER_ENGINE_ID\n",
            encoding="utf-8",
        )
        owner = self.repository / "scripts/test/relational-consumer-flow-online.py"
        owner.write_text(
            '"opengauss": ConsumerProfile(\nnamespace_kind="schema"\n'
            'identifier_quote=\'"\'\n'
            'fixture_script="business/scripts/online-opengauss-consumer-fixture.sh"\n'
            '"verification_owner": "deployment_profile"\n'
            '"schema_version": "addp.relational-consumer-flow-online/v1"\n'
            '"residual_resources": 0\n',
            encoding="utf-8",
        )
        for relative in (
            "scripts/test/online-hosted-opengauss-gate_test.py",
            "scripts/test/online-engine-registration_test.py",
            "scripts/test/online-opengauss-consumer-fixture_test.py",
            "scripts/test/relational-consumer-flow-online_test.py",
            "system/backend/cmd/online-test-fixture/main_test.go",
        ):
            path = self.repository / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture\n", encoding="utf-8")
        identity = self.repository / "system/backend/cmd/online-test-fixture/main.go"
        identity.write_text(
            'engineProvisionerRoleKey = "tenant.infrastructure_administrator"\n'
            'repository.GetActiveBuiltinRoleByKey(ctx, engineProvisionerRoleKey)\n'
            'RoleKey: "online." + strings.ReplaceAll(*suite, "-", "_")\n'
            'permissions, err := suitePermissions(*suite)\n'
            'PermissionKeys: permissions\n'
            '"ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN"\n',
            # The guard owns consumer permissions, not unrelated preparation roles.
            encoding="utf-8",
        )
        identity.write_text(identity.read_text() + 'var consumerPermissions = []string{\n"manager.data_item.read",\n}\n'
                            + 'var pgPreparationPermissions = []string{"system.engine.read"}\n')

        CHECK.validate_opengauss_consumer_flow_profile(
            self.repository, {"opengauss-consumer-flow"}
        )

        hosted_text = hosted.read_text(encoding="utf-8")
        for preparation in (
            "python3 scripts/test/relational-consumer-flow-online.py --initialize-source-read",
            "unset ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN",
        ):
            hosted.write_text(hosted_text.replace(preparation, "removed", 1), encoding="utf-8")
            with self.assertRaisesRegex(CHECK.RegistrationError, "Hosted profile is missing"):
                CHECK.validate_opengauss_consumer_flow_profile(self.repository, {"opengauss-consumer-flow"})
        hosted.write_text(hosted_text, encoding="utf-8")

        owner_text = owner.read_text(encoding="utf-8")
        owner.write_text(owner_text + '"system.engine.read"\n', encoding="utf-8")
        with self.assertRaisesRegex(CHECK.RegistrationError, "consumer must not access"):
            CHECK.validate_opengauss_consumer_flow_profile(
                self.repository, {"opengauss-consumer-flow"}
            )
        owner.write_text(owner_text, encoding="utf-8")

        identity_text = identity.read_text(encoding="utf-8")
        identity.write_text(
            identity_text.replace('var consumerPermissions = []string{', 'var consumerPermissions = []string{\n"system.engine.read",'), encoding="utf-8"
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "consumer role must not"):
            CHECK.validate_opengauss_consumer_flow_profile(
                self.repository, {"opengauss-consumer-flow"}
            )
        identity.write_text(identity_text, encoding="utf-8")

        infra_up = self.repository / "scripts/infra/up.sh"
        infra_up_text = infra_up.read_text(encoding="utf-8")
        infra_up.write_text(
            infra_up_text.replace(
                "docker build --file scripts/infra/Dockerfile.postgres", "docker build"
            ),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "Infra lifecycle"):
            CHECK.validate_opengauss_consumer_flow_profile(
                self.repository, {"opengauss-consumer-flow"}
            )
        infra_up.write_text(infra_up_text, encoding="utf-8")

        fixture.write_text(
            fixture.read_text(encoding="utf-8").replace("MERGE INTO", ""),
            encoding="utf-8",
        )
        with self.assertRaisesRegex(CHECK.RegistrationError, "MERGE INTO"):
            CHECK.validate_opengauss_consumer_flow_profile(
                self.repository, {"opengauss-consumer-flow"}
            )


class ExecutionRunnerCIRegistrationTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="addp-execution-ci-registration-")
        self.addCleanup(self.temporary.cleanup)
        self.repository = Path(self.temporary.name)
        subprocess.run(["git", "init", "-q", str(self.repository)], check=True)
        self.workflow = self.repository / ".github/workflows/platform-ci.yml"
        self.workflow.parent.mkdir(parents=True)
        self.source = SCRIPT.parents[2]
        shutil.copy2(self.source / "Makefile", self.repository / "Makefile")
        self.original = (self.source / ".github/workflows/platform-ci.yml").read_text()
        self.workflow.write_text(self.original)

    def test_execution_runner_has_independent_canonical_job(self):
        CHECK.validate_execution_runner_ci(self.repository)

    def test_execution_runner_allows_only_the_deep_gate_admission_guard(self):
        guard = "    if: github.event_name != 'pull_request' || github.event.label.name == 'ci-deep-ready'\n"
        self.assertIn(guard, self.original)
        for replacement in (
            "    if: always()\n",
            "    if: github.event_name != 'pull_request'\n",
            "    if: github.event_name == 'push'\n",
        ):
            with self.subTest(replacement=replacement):
                self.workflow.write_text(self.original.replace(guard, replacement))
                with self.assertRaisesRegex(CHECK.RegistrationError, "wire its own selector"):
                    CHECK.validate_execution_runner_ci(self.repository)
        self.workflow.write_text(self.original)

    def test_execution_push_requires_matching_pr_plan(self):
        from unittest.mock import patch

        (self.repository / ".node-version").write_text("24\n")
        go = self.repository / "system/backend/go.mod"
        go.parent.mkdir(parents=True)
        go.write_text("go 1.24.2\ntoolchain go1.24.7\n")
        env = {"ADDP_CI_EVENT": "push", "GITHUB_REF": "refs/heads/main", "ADDP_CI_GH_TOKEN": "fixture",
               "ADDP_CI_HEAD": "a"*40, "ADDP_CI_BEFORE": "b"*40}
        record = {"workflow_sha": "c"*40, "workflow": "Platform CI", "gate_outcome": None, "failure_stage": None}
        logs = "\n".join("2026-12-16T07:27:07Z " + line for line in (
            "node: v24.22.3", "go version go1.24.7 linux/amd64", "##[group]Run make check-node-runtime",
            "  ADDP_CI_EVENT: pull_request", "  ADDP_CI_HEAD: " + record["workflow_sha"],
            "  ADDP_CI_PR_BASE: " + env["ADDP_CI_BEFORE"], "Execution checks: make test-execution-online-ci-runner",
        ))
        def source(text=logs, event=env, result=record):
            def evidence(repo, context, workflow, gates):
                self.assertEqual(workflow, "platform-ci.yml")
                job, gate, steps = gates["Execution online CI runner"]
                self.assertEqual((job, gate), ("execution-online-ci-runner", "Execution online CI runner"))
                self.assertEqual(steps, {"Check out repository", "Set up Node.js",
                                        "Set up Go for execution fixture regressions",
                                        "Run execution online CI runner", "Summarize execution online CI runner"})
                if text:
                    yield {}, result, text, "source"
            return CHECK.execution_pr_source(self.repository, event, {"same_tree_pr_jobs": evidence})

        full = ["make", "test-execution-online-ci-runner"]
        plan = patch.object(CHECK, "execution_plan", return_value=full)
        expected = plan.start()
        self.addCleanup(plan.stop)
        self.assertEqual(source(), "source")
        expected.assert_called_once_with(self.repository, env)
        scoped = ["make", "test-monitor-traces-local-runner", "test-raster-sample-points-preparation"]
        focused = logs.replace(" ".join(full), " ".join(scoped))
        self.assertFalse(source(focused))
        expected.return_value = scoped
        self.assertEqual(source(focused), "source")
        for actual in (full, scoped[:-1], [*scoped, "test-extra"], [scoped[0], *reversed(scoped[1:])]):
            self.assertFalse(source(logs.replace(" ".join(full), " ".join(actual))))
        expected.return_value = ["make"]
        self.assertFalse(source(logs.replace(" ".join(full), "make")))
        expected.return_value = full
        for before, after in (("v24.", "v22."), ("go1.24.7", "go1.24.6"), ("linux/amd64", "linux/arm64"),
                              ("check-node-runtime", "true"), ("pull_request", "push"),
                              ("c"*40, "d"*40), ("b"*40, "a"*40),
                              ("test-execution-online-ci-runner", "test-online-registration-unit")):
            with self.subTest(before=before):
                self.assertFalse(source(logs.replace(before, after)))
        for text in ("", logs + "\n" + logs):
            self.assertFalse(source(text))
        for field in ("gate_outcome", "failure_stage"):
            self.assertFalse(source(result=record | {field: "failure"}))
        for change in ({"ADDP_CI_EVENT": "pull_request"}, {"ADDP_CI_EVENT": "schedule"},
                       {"GITHUB_REF": "refs/heads/other"}, {"ADDP_CI_GH_TOKEN": ""}):
            self.assertFalse(source(event=env | change))

    def test_execution_selection_records_verified_source_only_for_selected_inputs(self):
        from unittest.mock import patch

        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=CI", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        guide = "orchestrator/docs/参数化模板说明.md"
        (self.repository / "Makefile").write_text(f"test-execution-online-ci-runner:\n\t@cat {guide}\n")
        git("add", ".")
        git("commit", "-qm", "base")
        base = git("rev-parse", "HEAD")
        output, summary = (self.repository / ".git" / name for name in ("output", "summary"))
        env = {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": base, "GITHUB_OUTPUT": str(output),
               "GITHUB_STEP_SUMMARY": str(summary)}
        for path, match in (("AGENTS.md", False), (guide, True), ("system/backend/service.go", True)):
            file = self.repository / path
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_text("sample\n")
            git("add", path)
            git("commit", "-qm", path)
            env["ADDP_CI_BEFORE"], env["ADDP_CI_HEAD"] = env.get("ADDP_CI_HEAD", base), git("rev-parse", "HEAD")
            for url in ("", "https://github.com/example/project/actions/runs/1/job/2"):
                output.write_text("")
                summary.write_text("")
                with patch.object(CHECK, "execution_pr_source", return_value=url) as source:
                    CHECK.select_execution_runner(self.repository, env)
                self.assertEqual(source.call_count, int(match))
                self.assertEqual(output.read_text().strip(), "run=true" if match and not url else "run=false")
                self.assertEqual(bool(summary.read_text()), bool(match and url))
                if match and url:
                    self.assertIn(url, summary.read_text())

    def test_execution_registration_follows_readers_not_the_job_wrapper(self):
        registration = "scripts/ci/check-online-ci-registration.py"
        files = [registration, "scripts/ci/check-online-ci-registration_test.py",
                 "scripts/ci/select-module-gate.py", "scripts/ci/select-module-gate_test.py",
                 "scripts/test/changed-gate.py", "scripts/test/changed-gate_test.py",
                 "docs/spec/testing/CI与交付规范.md"]
        full = ["test-execution-online-ci-runner"]
        self.assertEqual(["test-monitor-traces-local-runner"], CHECK.execution_targets(self.source, files))
        for extra in ("scripts/test/online-gate.py", "common/execution/events.go",
                      "Makefile", ".github/workflows/platform-ci.yml"):
            self.assertEqual(full, CHECK.execution_targets(self.source, files + [extra]))
        make = self.repository / "Makefile"
        root = "test-execution-online-ci-runner: test-first test-second\n"
        consumers = ("test-first:\n\t@cat " + registration + "\n"
                     "test-second:\n\t@cat scripts/test/changed-gate.py\n")
        make.write_text(root + consumers)
        self.assertEqual(["test-first", "test-second"], CHECK.execution_targets(self.repository, files))
        make.write_text(root + "\t@cat " + registration + "\n" + consumers)
        self.assertEqual(full, CHECK.execution_targets(self.repository, files))
        make.write_text(root + consumers.replace(registration, "not-the-reader"))
        self.assertEqual(full, CHECK.execution_targets(self.repository, files))
        self.assertIn(registration, CHECK.execution_runner_ci_inputs(self.repository))

    def test_execution_runs_raster_parent_once_and_keeps_focused_permissions(self):
        def plan(*targets):
            return subprocess.check_output(
                ["make", "-n", *targets], cwd=self.source, text=True,
            ).splitlines()

        source = (self.source / "Makefile").read_text()
        focused = {}
        for name, _, body, _ in CHECK.make_target_definitions(source):
            match = re.search(r"\$\(call raster_source_subtest,(RasterHostedSourcePreparation/raster-[a-z0-9-]+)\)", body)
            if match:
                focused[name] = match[1]
        self.assertIn("test-raster-viewshed-preparation", focused)
        command = "cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run '{}' -count=1"
        individual = plan(*focused)
        full = plan("test-execution-online-ci-runner")
        self.assertEqual([command.format("RasterHostedSourcePreparation")],
                         [line for line in full if "RasterHostedSourcePreparation" in line])
        for name, case in focused.items():
            with self.subTest(target=name):
                self.assertIn(command.format(case), individual)
        # Syntax checks and Python assertions still run in the aggregate.
        for line in individual:
            if line.startswith(("bash -n ", "python3 -m unittest ")):
                self.assertIn(line, full)

    def test_execution_common_go_changes_keep_real_go_fixtures(self):
        files = ["common/execution/task_execution.go", "common/execution/id_backfill_test.go",
                 "common/infra/database/databasetest/commit.go", "common/schema/worker_recovery_test.go",
                 "manager/backend/internal/repository/bounded_execution_queue_repository_test.go",
                 "system/backend/internal/iam/revocation_recovery_test.go",
                 "system/backend/internal/migration/oceanbase_tenant_administration_test.go",
                 "scripts/test/common-mysql-data-protection-gate.sh", "scripts/test/platform-oceanbase-cluster.sh",
                 "scripts/test/platform-oceanbase-cluster_test.py", "docs/spec/testing/CI与交付规范.md"]
        full = ["test-execution-online-ci-runner"]
        self.assertEqual(["test-monitor-traces-local-runner", "test-raster-focal-neighborhood-preparation",
                          "test-raster-sample-points-preparation"], CHECK.execution_targets(self.source, files))
        for extra in ("common/go.mod", "system/backend/internal/iam/revocation.go",
                      "scripts/test/online-gate.py", "scripts/test/runtime-new.sh"):
            self.assertEqual(full, CHECK.execution_targets(self.source, files + [extra]))
        make = self.repository / "Makefile"
        original = make.read_text()
        make.write_text(original.replace("test-execution-online-ci-runner:",
                                         "test-execution-online-ci-runner: test-read") +
                        "\ntest-read:\n\t@cat " + files[0] + "\n")
        self.assertEqual(full, CHECK.execution_targets(self.repository, files))

    def test_embedded_grant_catalog_keeps_go_owners_and_falls_back_on_new_consumers(self):
        root = "system/backend/internal/migration/"
        sql = root + "mysql_source_grant_catalog/001_fulfillment_outcomes.sql"
        files = [root + "catalog_test.go", sql, root + "mysql_source_grant_catalog/002_source_grants.sql"]
        focused = ["test-monitor-traces-local-runner", "test-raster-focal-neighborhood-preparation",
                   "test-raster-sample-points-preparation"]
        full = ["test-execution-online-ci-runner"]
        self.assertEqual(focused, CHECK.execution_targets(self.source, files))
        for changed in ([], files + [root + "catalog.go"], [root + "other.sql"]):
            self.assertEqual(full, CHECK.execution_targets(self.source, changed))
        makefile = self.repository / "Makefile"
        original = makefile.read_text()
        for changed in (original.replace("RasterHostedSourcePreparation' -count=1", "Other' -count=1"),
                        original.replace("test-execution-online-ci-runner:", "test-execution-online-ci-runner: test-reader") +
                        "\ntest-reader:\n\t@cat " + sql + "\n"):
            makefile.write_text(changed)
            self.assertEqual(full, CHECK.execution_targets(self.repository, files))

    def test_execution_keeps_all_readers_of_private_online_tests(self):
        ocean = "scripts/test/online-oceanbase-consumer-fixture_test.py"
        tidb = "scripts/test/tidb-node-read-online_test.py"
        files = [ocean, tidb]
        self.assertEqual(CHECK.execution_targets(self.source, files), [
            "test-oceanbase-online-runner", "test-tidb-online-runner", "test-monitor-traces-local-runner",
        ])
        full = ["test-execution-online-ci-runner"]
        makefile = self.repository / "Makefile"
        root = "test-execution-online-ci-runner: test-a test-b\n"
        readers = f"test-a:\n\t@cat {ocean}\ntest-b:\n\t@cat {ocean}\n"
        makefile.write_text(root + readers)
        self.assertEqual(CHECK.execution_targets(self.repository, [ocean]), ["test-a", "test-b"])
        for mixed in (files, [ocean, "system/backend/main.go"], ["scripts/test/online-hosted-hdfs-gate_test.py"]):
            self.assertEqual(CHECK.execution_targets(self.repository, mixed), full)
        makefile.write_text(root + f"\t@cat {ocean}\n" + readers)
        self.assertEqual(CHECK.execution_targets(self.repository, [ocean]), full)

    def test_raster_fixture_keeps_trace_reader_and_falls_back_on_mixed_changes(self):
        path = "engines/geopython-workflow/test_online_raster_fixture.py"
        self.assertEqual(CHECK.execution_targets(self.source, [path], raster_fixture=True),
                         ["test-monitor-traces-local-runner"])
        full = ["test-execution-online-ci-runner"]
        self.assertEqual(CHECK.execution_targets(self.source, [path, "Makefile"]), full)
        (self.repository / "Makefile").write_text("test-execution-online-ci-runner: test-other\ntest-other:\n\t@true\n")
        self.assertEqual(CHECK.execution_targets(self.repository, [path], raster_fixture=True), full)

    def test_curvature_checks_follow_make_consumers_and_fall_back_to_full(self):
        files = [
            "business/scripts/online-raster-curvature-fixture.py",
            "business/scripts/online-raster-profile-curvature-fixture.py",
            "business/scripts/online-raster-plan-curvature-fixture.py",
            "business/scripts/online-raster-tangential-curvature-fixture.py",
            "engines/geopython-workflow/test_online_curvature_fixture.py",
        ]
        self.assertEqual(set(CHECK.execution_targets(self.source, files)), {
            "test-monitor-traces-local-runner", "test-raster-spi-preparation",
            "test-raster-surface-area-preparation", "test-raster-focal-percentile-preparation",
            "test-raster-sieve-preparation",
        })
        full = ["test-execution-online-ci-runner"]
        for changed in ([], files + ["Makefile"], files + ["system/backend/main.go"],
                        ["business/scripts/online-raster-new-curvature-fixture.py"]):
            self.assertEqual(full, CHECK.execution_targets(self.source, changed))
        makefile = self.repository / "Makefile"
        root = "test-execution-online-ci-runner: test-direct test-second\n"
        children = f"test-direct:\n\t@cat {files[0]}\ntest-second:\n\t@cat {files[0]}\n"
        makefile.write_text(root + children)
        self.assertEqual(["test-direct", "test-second"], CHECK.execution_targets(self.repository, files[:1]))
        self.assertEqual(full, CHECK.execution_targets(self.repository, files))
        makefile.write_text(root + f"\t@cat {files[0]}\n" + children)
        self.assertEqual(full, CHECK.execution_targets(self.repository, files[:1]))

    def test_execution_parallel_plan_preserves_commands_and_failure_status(self):
        from unittest.mock import patch

        syntax = "test-execution-online-ci-syntax"
        trace = "test-monitor-traces-local-runner"
        full = "test-execution-online-ci-runner"
        env = {"ADDP_CI_EVENT": "push", "ADDP_CI_HEAD": "HEAD"}
        calls = []

        def dry_run(command, *, cwd, check):
            self.assertEqual(self.repository, cwd)
            self.assertTrue(check)
            calls.append(command)

        with patch.object(CHECK.subprocess, "run", side_effect=dry_run):
            CHECK.run_execution_checks(self.repository, env)
        self.assertEqual(calls[0], ["make", syntax])
        self.assertEqual(len(calls), 3)
        self.assertIn(["make", trace], calls)

        def recipes(command):
            return subprocess.check_output(
                [*command, "-n", "--no-print-directory"], cwd=self.source, text=True,
            ).splitlines()

        self.assertCountEqual([line for args in calls for line in recipes(args)], recipes(["make", full]))
        for failed in (syntax, trace, full):
            def invoke(command, *, cwd, check):
                if command[-1] == failed:
                    raise subprocess.CalledProcessError(2, command)

            with self.subTest(failed=failed), patch.object(CHECK.subprocess, "run", side_effect=invoke) as run:
                with self.assertRaises(subprocess.CalledProcessError) as error:
                    CHECK.run_execution_checks(self.repository, env)
                self.assertEqual(error.exception.cmd[-1], failed)
                self.assertEqual(run.call_count, 1 if failed == syntax else 3)

    def test_execution_checks_propagate_make_failure_without_base(self):
        from unittest.mock import patch
        # A shared dependency must keep the original single Make invocation.
        make = self.repository / "Makefile"
        make.write_text(make.read_text().replace("test-monitor-traces-local-runner:",
                                                 "test-monitor-traces-local-runner: test-shared"))
        failure = subprocess.CalledProcessError(2, ["make"])
        with patch.object(CHECK.subprocess, "run", side_effect=failure) as run:
            with self.assertRaises(subprocess.CalledProcessError):
                CHECK.run_execution_checks(self.repository, {"ADDP_CI_EVENT": "push", "ADDP_CI_HEAD": "HEAD"})
            run.assert_called_once_with(["make", "test-execution-online-ci-runner"], cwd=self.repository, check=True)

    def test_execution_inputs_ignore_runtime_files_but_keep_source_and_tracked_fixtures(self):
        (self.repository / ".gitignore").write_text(".dev-*/\n*.bin\n")
        consumer = self.repository / "scripts/test/runner_test.py"
        consumer.parent.mkdir(parents=True)
        consumer.write_text("from pathlib import Path\n"
                            "Path('.dev-bins/addp-manager').exists()\n"
                            "Path('.dev-pids/manager.pid').exists()\n"
                            "Path('fixtures/source.bin').read_bytes()\n"
                            "Path('new-owner/source.py').read_text()\n")
        (self.repository / "Makefile").write_text(
            "test-execution-online-ci-runner:\n\t@python3 scripts/test/runner_test.py\n")
        for relative in (".dev-bins/addp-manager", ".dev-pids/manager.pid",
                         "fixtures/source.bin", "new-owner/source.py"):
            path = self.repository / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("# source or controlled runtime fixture\n")
        subprocess.run(["git", "add", "-f", "fixtures/source.bin"],
                       cwd=self.repository, check=True)
        inputs = CHECK.execution_runner_ci_inputs(self.repository)
        self.assertNotIn(".dev-bins/addp-manager", inputs)
        self.assertNotIn(".dev-pids/manager.pid", inputs)
        self.assertIn("fixtures/source.bin", inputs)
        self.assertIn("new-owner/source.py", inputs)

    def test_execution_runner_rejects_missing_dependent_skipped_or_masked_job(self):
        import re
        job = re.search(r"(?ms)^  execution-online-ci-runner:\n.*?(?=^  [a-zA-Z0-9_-]+:\n|\Z)", self.original)
        self.assertIsNotNone(job, "independent execution runner job must be registered")
        body = job.group()
        mutations = (
            (body, ""),
            ("    name: Execution online CI runner", "    needs: platform-consistency\n    name: Execution online CI runner"),
            ("    name: Execution online CI runner", "    if: false\n    name: Execution online CI runner"),
            ("    timeout-minutes: 10", "    timeout-minutes: 30"),
            ("    steps:", "    continue-on-error: true\n    steps:"),
            ("    steps:", "    concurrency: execution-runner\n    steps:"),
            ("    steps:", "    strategy: {}\n    steps:"),
            ("    needs: platform-build-scope", "    needs: platform-consistency"),
            ("    if: needs.platform-build-scope.outputs.execution_online == 'true'", "    if: always()"),
            ("actions/setup-node@", "unregistered/action@"),
            ("actions/setup-go@", "unregistered/action@"),
            ("go-version-file: system/backend/go.mod", "go-version: 1.26"),
            ("            common/go.sum", "            unrelated/go.sum"),
            ("--run-execution-checks", "--select-execution-runner"),
            ("ADDP_CI_PR_BASE: ${{ github.event.pull_request.base.sha }}", 'ADDP_CI_PR_BASE: "HEAD^"'),
            ("--run-execution-checks", "--run-execution-checks || true"),
            ("make check-node-runtime", "true"),
            ("        run: |\n          make check-node-runtime", "        if: false\n        run: |\n          make check-node-runtime"),
            ("if: always()", "if: success()"),
            ('selected: "true"', 'selected: "false"'),
            ("status: ${{ job.status }}", 'status: "success"'),
            ("node-version-file: .node-version", "node-version: 24"),
        )
        for old, new in mutations:
            with self.subTest(old=old, new=new):
                self.workflow.write_text(self.original.replace(body, body.replace(old, new)))
                with self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_execution_runner_ci(self.repository)
        self.workflow.write_text(self.original)

    def test_execution_runner_rejects_missing_or_forced_upstream_selection(self):
        changes = (
            ("github.event_name == 'push' && github.ref == 'refs/heads/main' && github.token || ''", "github.token"),
            ("steps.execution_online.outputs.run", "steps.production_owner.outputs.run"),
            ("        id: execution_online", "        if: false\n        id: execution_online"),
            ("        id: execution_online\n        env:", "        id: execution_online\n        env:\n          ADDP_CI_FORCE: true"),
            ("        id: execution_online\n        env:\n          ADDP_CI_BEFORE: ${{ steps.image_control.outputs.only == 'true' && github.sha || github.event.before }}",
             '        id: execution_online\n        env:\n          ADDP_CI_BEFORE: "HEAD^"'),
            ("          ADDP_CI_EVENT: ${{ steps.image_control.outputs.only == 'true' && 'push' || github.event_name }}",
             "          ADDP_CI_EVENT: push"),
        )
        for old, new in changes:
            with self.subTest(old=old):
                self.assertIn(old, self.original)
                self.workflow.write_text(self.original.replace(old, new))
                with self.assertRaises(CHECK.RegistrationError):
                    CHECK.validate_execution_runner_ci(self.repository)

    def test_execution_runner_retains_the_focused_selector(self):
        self.workflow.write_text(self.original.replace("--select-execution-runner", ""))
        with self.assertRaisesRegex(CHECK.RegistrationError, "canonical input inventory"):
            CHECK.validate_execution_runner_ci(self.repository)

    def test_execution_inventory_discovers_new_source_dependencies(self):
        dependency = self.repository / "new-owner/runner-source.py"
        dependency.parent.mkdir()
        dependency.write_text("# newly consumed source\n")
        test = self.repository / "scripts/test/runner-source_test.py"
        test.parent.mkdir(parents=True)
        makefile = self.repository / "Makefile"
        makefile.write_text("test-execution-online-ci-runner:\n\t@python3 scripts/test/runner-source_test.py\n")
        package = self.repository / "future_owner"
        package.mkdir(); (package / "source.py").write_text("# imported future owner\n")
        for code, missing in (("from pathlib import Path\nPath('new-owner/runner-source.py').read_text()\n", "new-owner/runner-source.py"),
                              ("from pathlib import Path\n(Path.cwd() / 'new-owner' / 'runner-source.py').read_text()\n", "new-owner/runner-source.py"),
                              ("from future_owner import source\n", "future_owner/source.py"),
                              ("import importlib\nimportlib.import_module('future_owner.source')\n", "future_owner/source.py")):
            with self.subTest(code=code):
                test.write_text(code)
                self.assertIn(missing, CHECK.execution_runner_ci_inputs(self.repository))

    def test_execution_trace_does_not_read_manager_table_registration(self):
        tables = {f"scripts/test/manager-{kind}-online_test.py"
                  for kind in ("orc", "avro", "feather", "delimited")}
        inputs = CHECK.execution_runner_ci_inputs(self.source)
        self.assertFalse(tables & inputs, tables & inputs)
        self.assertTrue({CHECK.ONLINE_REGISTRATION, "scripts/ci/check-execution-trace-local-registration_test.py",
                         "scripts/test/manager-tiff-metadata-grant-online_test.py",
                         "scripts/test/execution-navigation-local_test.mjs"} <= inputs)
        registration = self.repository / CHECK.ONLINE_REGISTRATION
        registration.parent.mkdir(parents=True)
        registration.write_text(SCRIPT.read_text())
        trace = "scripts/ci/check-execution-trace-local-registration_test.py"
        reader = self.repository / trace
        shutil.copy2(self.source / trace, reader)
        make = self.repository / "Makefile"
        make.write_text(f"test-execution-online-ci-runner:\n\t@python3 {trace}\n")
        (self.repository / "scripts/test").mkdir()
        for path in tables:
            (self.repository / path).touch()
        self.assertFalse(tables & CHECK.execution_runner_ci_inputs(self.repository))
        with reader.open("a") as stream:
            stream.write("Path('scripts/test/manager-avro-online_test.py').read_text()\n")
        with registration.open("a") as stream:
            stream.write("\ndef another_reader():\n    return Path('scripts/test/manager-orc-online_test.py').read_text()\n")
        self.assertEqual(tables & CHECK.execution_runner_ci_inputs(self.repository),
                         {"scripts/test/manager-avro-online_test.py", "scripts/test/manager-orc-online_test.py"})
        with reader.open("a") as stream:
            stream.write("m.validate_manager_internal_artifact_lineage_profile(root, registered)\n")
        self.assertTrue(tables <= CHECK.execution_runner_ci_inputs(self.repository))
        shutil.copy2(self.source / trace, reader)
        with make.open("a") as stream:
            stream.write("\t@python3 scripts/ci/check-online-ci-registration.py\n")
        self.assertTrue(tables <= CHECK.execution_runner_ci_inputs(self.repository))

    def test_execution_distinguishes_public_origin_dispatch_from_a_real_source_read(self):
        observer = "scripts/test/compose-public-origin-online.py"
        self.assertNotIn(observer, CHECK.execution_runner_ci_inputs(self.source))
        dispatcher = self.repository / "scripts/test/online-gate.py"
        dispatcher.parent.mkdir(parents=True)
        dispatcher.write_text((self.source / "scripts/test/online-gate.py").read_text())
        (self.repository / observer).touch()
        (self.repository / "Makefile").write_text("test-execution-online-ci-runner:\n\t@python3 scripts/test/online-gate.py\n")
        self.assertIn("scripts/test/online-gate.py", CHECK.execution_runner_ci_inputs(self.repository))
        with dispatcher.open("a") as stream:
            stream.write(f"\nPath('{observer}').read_text()\n")
        self.assertIn(observer, CHECK.execution_runner_ci_inputs(self.repository))

    def test_execution_follows_direct_spark_connector_import(self):
        connector = "engines/spark-workflow/spark_dependencies.py"
        (self.repository / connector).parent.mkdir(parents=True, exist_ok=True)
        (self.repository / connector).touch()
        reader = self.repository / "scripts/reader.py"
        reader.parent.mkdir(exist_ok=True)
        reader.write_text("from spark_dependencies import configure_spark_dependencies\n")
        (self.repository / "Makefile").write_text("test-execution-online-ci-runner:\n\t@python3 scripts/reader.py\n")
        self.assertIn(connector, CHECK.execution_runner_ci_inputs(self.repository))

    def test_execution_keeps_direct_ci_tool_inputs(self):
        build = "scripts/ci/check-build-registration.py"
        selector = "scripts/ci/select-gate-by-paths.sh"
        for path in (build, selector):
            (self.repository / path).parent.mkdir(parents=True, exist_ok=True)
            (self.repository / path).touch()
        (self.repository / "Makefile").write_text(
            f"test-execution-online-ci-runner:\n\t@python3 {build}\n\t@bash {selector}\n")
        self.assertTrue({build, selector} <= CHECK.execution_runner_ci_inputs(self.repository))

    def test_execution_distinguishes_raster_fixture_source_from_executed_imports(self):
        makefile = self.repository / "Makefile"
        fixture = "engines/geopython-workflow/test_online_surface_area_fixture.py"
        product = "engines/geopython-workflow/operators/raster_compute.py"
        test = "engines/geopython-workflow/test_raster_compute.py"
        for path in (fixture, product, test):
            (self.repository / path).parent.mkdir(parents=True, exist_ok=True)
            (self.repository / path).touch()
        (self.repository / fixture).write_text("from operators import raster_compute\n")
        reader = self.repository / "scripts/reader.py"
        reader.parent.mkdir(exist_ok=True)
        reader.write_text(f"from pathlib import Path\nPath('{fixture}').read_text()\n")
        makefile.write_text("test-execution-online-ci-runner:\n\t@python3 scripts/reader.py\n")
        inputs = CHECK.execution_runner_ci_inputs(self.repository)
        self.assertIn(fixture, inputs)
        self.assertNotIn(product, inputs)
        makefile.write_text(f"test-execution-online-ci-runner:\n\t@python3 {fixture}\n\t@cat {test}\n")
        self.assertTrue({fixture, product, test} <= CHECK.execution_runner_ci_inputs(self.repository))

    def test_execution_input_parsing_reuses_identical_source_and_resolves_each_location(self):
        from unittest.mock import patch

        makefile = self.repository / "Makefile"
        makefile.write_text("test-execution-online-ci-runner:\n\t@python3 case-a/main.py case-b/main.py\n")
        source = "from pathlib import Path\nPath('sibling-fixture.txt').read_text()\n"
        for dirname in ("case-a", "case-b"):
            folder = self.repository / dirname
            folder.mkdir()
            (folder / "main.py").write_text(source)
            (folder / "sibling-fixture.txt").touch()

        with patch.object(CHECK.ast, "parse", wraps=CHECK.ast.parse) as parse:
            inputs = CHECK.execution_runner_ci_inputs(self.repository)
            self.assertTrue({"case-a/sibling-fixture.txt", "case-b/sibling-fixture.txt"} <= inputs)
            self.assertEqual(1, parse.call_count)

            (self.repository / "case-a/sibling-fixture.txt").unlink()
            (self.repository / "case-b/updated-fixture.txt").touch()
            (self.repository / "case-b/main.py").write_text(source.replace("sibling-fixture", "updated-fixture"))
            inputs = CHECK.execution_runner_ci_inputs(self.repository)
            self.assertIn("case-b/updated-fixture.txt", inputs)
            self.assertTrue({"case-a/sibling-fixture.txt", "case-b/sibling-fixture.txt"}.isdisjoint(inputs))
            self.assertEqual(2, parse.call_count)

    def test_execution_runner_real_selector_keeps_code_and_docs_evidence_separate(self):
        import os
        import shlex
        from contextlib import chdir, redirect_stdout
        from io import StringIO
        from unittest.mock import patch

        step = re.search(r"(?ms)^      - name: Select execution online CI runner\n.*?(?=^      - name:|\Z)", self.original)
        self.assertIsNotNone(step)
        selector = re.search(r"(?m)^        run: (.+)$", step[0])[1]
        arguments = shlex.split(selector)
        script = self.source / arguments[1]
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=CI test", "-c", "user.email=ci@example.invalid", *args], cwd=self.repository, text=True).strip()
        git("init", "-q", "-b", "main")
        (self.repository / "Makefile").write_text(
            "test-execution-online-ci-runner:\n"
            "\t@python3 scripts/test/cleanup-native-effects-online.py\n"
            "\t@node --check console/frontend/e2e/online/cleanup-execution.spec.js\n"
            "\t@node --check manager/frontend/e2e/geometry-preview-support.js\n"
            "\t@node --check console/frontend/e2e/consumed.spec.js\n"
            "\t@cat common/schema/consumed_test.go\n"
            "\t@cat transfer/backend/internal/continuous/consumed.go\n"
            "\t@cat scripts/prod/k3s-release.md\n"
            "\t@cat system/CLAUDE.md\n"
            "\t@cat system/docs/IAM数据模型与迁移规范.md\n"
            "\t@cat docs/spec/workflow/矢量算子契约.md\n"
            "\t@cat manager/docs/验收夹具.md\n")
        git("add", "."); git("commit", "-qm", "baseline")
        cases = []
        for relative in ("Makefile", ".node-version", ".github/actions/ci-gate-summary/action.yml",
                         "scripts/test/cleanup-native-effects-online.py", "business/scripts/online-continuous-fixture.sh",
                         "console/frontend/e2e/online/cleanup-execution.spec.js", "engines/geopython-workflow/test_online_vector_zonal_percentile_fixture.py",
                         "transfer/backend/internal/continuous/consumed.go",
                         "scripts/prod/k3s-release.md", "scripts/prod/deploy.sh",
                         "console/frontend/e2e/consumed.spec.js", "console/frontend/e2e/shared.fixture.js",
                         "manager/docs/验收夹具.md", "manager/docs/docs.go", "system/CLAUDE.md",
                         "system/docs/IAM数据模型与迁移规范.md",
                         "orchestrator/docs/数据库架构.md", "docs/spec/workflow/矢量算子契约.md",
                         "graph/frontend/Dockerfile", "manager/frontend/e2e/geometry-preview-support.js",
                         "common-frontend/basic/src/components/MonitorExecutionsButton.vue",
                         "system/backend/internal/api/cdc_source_replication_test.go",
                         "system/backend/cmd/online-test-fixture/main.go", "transfer/backend/internal/planner/online_write_failure_contract_test.go",
                         "common/schema/consumed_test.go", "common/httptrace/execution.go", "develop/backend/internal/repository/execution_trace.go",
                         "nginx/nginx.conf", "orchestrator/backend/internal/service/execution_trace.go"):
            before = git("rev-parse", "HEAD")
            code = self.repository / relative
            code.parent.mkdir(parents=True, exist_ok=True)
            with code.open("a") as stream:
                stream.write("# consumed input change\n")
            git("add", "."); git("commit", "-qm", "one consumed input")
            head = git("rev-parse", "HEAD")
            cases.extend((("push", before, head, True), ("pull_request", before, head, True)))
        code_sha = git("rev-parse", "HEAD")
        # The workflow projects a verified image-only round onto an empty range.
        cases.append(("push", code_sha, code_sha, False))
        for relative in ("engines/spark-workflow/spark_dependencies.py",
                         "scripts/prod/k3s-lima-watch.py",
                         "engines/geopython-workflow/operators/raster_compute.py",
                         "engines/geopython-workflow/test_raster_compute.py", "docs/spec/workflow/栅格算子契约.md",
                         "common/schema/execution_resources_test.go", "docs/books/unrelated.md", "docs/plan/unrelated.md",
                         "common/CLAUDE.md", "common/README.md", "scripts/CLAUDE.md", "manager/CLAUDE.md",
                         "scripts/docs/Online数据保护.md", "engines/geopython-workflow/operators/README.md",
                         "common-frontend/basic/src/utils/engineApprovalInitialization.mjs",
                         "common-frontend/basic/tests/engineApprovalInitialization.test.mjs",
                         "system/frontend/e2e/engine-data-authorization.e2e.js",
                         "manager/frontend/e2e/netcdf-preview.spec.js",
                         "manager/frontend/src/components/explorer/NetCDFGlobePreview.vue",
                         "manager/docs/数据预览与资源树实现规范.md", "orchestrator/docs/参数化模板说明.md",
                         "scripts/infra/docs/指标中心与来源.md",
                         "console/frontend/e2e/online/compose-public-origin.spec.js",
                         "console/frontend/e2e/service-navigation.spec.js",
                         "common/format/plugins/csv/plugin.go", "common/format/plugins/csv/plugin_test.go",
                         ".github/workflows/release-and-t2-gates.yml", "scripts/ci/check-t2-ci-registration_test.py",
                         "transfer/backend/internal/continuous/data_runner.go",
                         "transfer/backend/internal/continuous/data_runner_test.go",
                         "scripts/ci/select-module-gate.py", "scripts/ci/select-image-services.py",
                         "scripts/ci/check-build-registration_test.py", "scripts/ci/select-image-services_test.py",
                         "scripts/ci/check-build-registration.py", "scripts/ci/select-gate-by-paths.sh",
                         "scripts/test/iceberg-table-read-online.py", "business/trino/config.py"):
            before = git("rev-parse", "HEAD")
            doc = self.repository / relative
            doc.parent.mkdir(parents=True, exist_ok=True); doc.write_text("unrelated documentation\n")
            git("add", "."); git("commit", "-qm", "unrelated docs")
            docs_sha = git("rev-parse", "HEAD")
            cases.extend((("push", before, docs_sha, False), ("pull_request", before, docs_sha, False)))
        cases.append(("schedule", code_sha, docs_sha, False))
        frontend = self.original.replace("id: frontends\n        env:", "id: frontends\n        env:\n          ONLY_FRONTEND: yes")
        self.assertNotEqual(self.original, frontend)
        self.workflow.write_text(frontend)
        ci_dir = self.repository / "scripts/ci"
        ci_dir.mkdir(parents=True, exist_ok=True)
        (ci_dir / "check-frontend-ci-registration.py").write_text("# frontend only\n")
        git("add", ".")
        git("commit", "-qm", "independent frontend selection")
        frontend_head = git("rev-parse", "HEAD")
        cases.extend((event, code_sha, frontend_head, False) for event in ("pull_request", "push", "schedule"))
        for old in ("name: Run execution online CI runner", "name: Select affected jobs", "contents: read"):
            self.assertIn(old, frontend)
            self.workflow.write_text(frontend.replace(old, old + " updated"))
            git("add", ".")
            git("commit", "-qm", "direct or shared configuration")
            cases.append(("pull_request", code_sha, git("rev-parse", "HEAD"), True))
        self.workflow.write_text(frontend)
        manager = self.repository / "manager/frontend/e2e/geometry-preview-support.js"
        manager.unlink()
        git("add", "-A")
        git("commit", "-qm", "remove consumed Manager input")
        mixed = git("rev-parse", "HEAD")
        cases.extend((event, code_sha, mixed, True) for event in ("pull_request", "push", "schedule"))
        cases.extend((("schedule", "", docs_sha, True), ("workflow_dispatch", code_sha, docs_sha, True)))
        # Keep a fresh interpreter per event and outcome. Other path cases
        # still exercise the workflow arguments, environment and real Git diff.
        cli_cases = set()
        for event, before, head, selected in cases:
            with self.subTest(event=event, head=head):
                output = self.repository / "selection-output"
                output.unlink(missing_ok=True)
                env = {k: v for k, v in os.environ.items() if not k.startswith("ADDP_CI_")}
                env.pop("GITHUB_REF", None)  # These fixtures compare direct commits, not the enclosing CI merge ref.
                env.update(ADDP_CI_EVENT=event, ADDP_CI_BEFORE=before, ADDP_CI_HEAD=head,
                           ADDP_CI_PR_BASE=before, GITHUB_OUTPUT=str(output))
                if event == "schedule":
                    env["ADDP_CI_SCHEDULE_BASE"] = before
                if (event, selected) not in cli_cases:
                    result = subprocess.run([arguments[0], str(script), *arguments[2:]], cwd=self.repository,
                                            env=env, capture_output=True, text=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    stdout = result.stdout
                    cli_cases.add((event, selected))
                else:
                    with (chdir(self.repository), patch.dict(os.environ, env, clear=True),
                          patch.object(sys, "argv", [str(script), *arguments[2:]]),
                          redirect_stdout(StringIO()) as captured):
                        self.assertEqual(CHECK.main(), 0)
                    stdout = captured.getvalue()
                self.assertEqual(output.read_text().strip(), "run=" + str(selected).lower())
                self.assertIn("selected:" if selected else "skipped:", stdout)



class SharedOnlineMakeGraphTest(unittest.TestCase):
    def test_registration_follows_dependency_and_recipe_edges_once(self):
        makefile = """root: test-first test-shared ## test-comment is not a dependency
\t@echo root

test-first: test-shared
\t@$(MAKE) test-second

test-second: test-shared
\t@echo second

test-shared:
\t@echo shared

test-comment:
\t@echo forbidden
"""
        commands = CHECK.make_target_commands(makefile, "root")
        self.assertEqual(commands.count("echo shared"), 1)
        self.assertIn("echo second", commands)
        self.assertNotIn("echo forbidden", commands)

    def test_suite_registry_tracks_content_and_checkout_without_sharing_edits(self):
        import os

        with tempfile.TemporaryDirectory() as directory:
            first, second = (Path(directory) / name for name in ("one", "two"))
            source = 'SUITES = {"first": __file__}\n'
            for root in (first, second):
                path = root / "scripts/test/online-gate.py"
                path.parent.mkdir(parents=True)
                path.write_text(source)
                self.assertEqual(CHECK.load_suite_registry(root), {"first": str(path)})
            CHECK.load_suite_registry(second).clear()
            self.assertIn("first", CHECK.load_suite_registry(second))
            stamp = path.stat().st_mtime_ns
            path.write_text(source.replace("first", "other"))
            os.utime(path, ns=(stamp, stamp))
            self.assertEqual(CHECK.load_suite_registry(second), {"other": str(path)})
            path.write_text("invalid !")
            with self.assertRaises(CHECK.RegistrationError):
                CHECK.load_suite_registry(second)

    def test_file_contract_reads_once_and_observes_edits_and_removal(self):
        from unittest.mock import patch

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            path = root / "Makefile"
            fragments = ("test-online-runner:", "$(MAKE) test-owner")
            path.write_text("test-online-runner: test-owner\n\ntest-owner:\n\t@true\n")
            with patch.object(Path, "read_text", autospec=True, side_effect=Path.read_text) as read:
                self.assertTrue(CHECK.file_contract_matches(root, path, fragments))
                read.assert_called_once_with(path)
            path.write_text("test-online-runner: test-other\n\ntest-owner:\n\t@true\n")
            self.assertFalse(CHECK.file_contract_matches(root, path, fragments))
            path.unlink()
            self.assertFalse(CHECK.file_contract_matches(root, path, fragments))

    def test_source_changes_invalidate_parsing_and_missing_edges_fail_closed(self):
        source = "test-online-runner: test-owner\n\t@echo aggregate\n\ntest-owner:\n\t@echo owner\n"
        self.assertTrue(CHECK.source_contract_contains(source, "$(MAKE) test-owner"))
        changed = source.replace("test-online-runner: test-owner", "test-online-runner:")
        self.assertFalse(CHECK.source_contract_contains(changed, "$(MAKE) test-owner"))
        self.assertTrue(CHECK.source_contract_contains(source, "$(MAKE) test-owner"))
        for attribute in ('.PHONY', '.NOTPARALLEL', '.SECONDARY'):
            with self.subTest(attribute=attribute):
                metadata_only = f"{attribute}: test-owner\n\n" + changed
                self.assertFalse(CHECK.source_contract_contains(metadata_only, "$(MAKE) test-owner"))
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            tests = root / "scripts/ci/check-online-ci-registration_test.py"
            tests.parent.mkdir(parents=True)
            original = "import unittest\nclass RequiredTest(unittest.TestCase):\n    def test_required(self):\n        assert True\n"
            tests.write_text(original)
            makefile = "test-online-runner:\n\t@python3 -m unittest scripts/ci/check-online-ci-registration_test.py\n"
            self.assertTrue(CHECK.source_contract_contains(makefile, "test_required", root))
            tests.write_text(original.replace("test_required", "test_removed"))
            self.assertFalse(CHECK.source_contract_contains(makefile, "test_required", root))
            tests.write_text("def helper():\n    def test_required():\n        assert True\n")
            self.assertFalse(CHECK.source_contract_contains(makefile, "test_required", root))
            tests.write_text(original)
            self.assertTrue(CHECK.source_contract_contains(makefile, "test_required", root))

    def test_real_online_make_plan_runs_shared_modules_once(self):
        root = SCRIPT.parents[2]
        plan = subprocess.run(["make", "--no-print-directory", "-n", "test-online-runner"],
                              cwd=root, check=True, capture_output=True, text=True, timeout=60).stdout
        contour = ("scripts/test/online-raster-contour-fixture_test.py",
                   "scripts/test/online-hosted-raster-contour-gate_test.py")
        for module in ("scripts/test/online-gate_test.py", "scripts/test/changed-gate_test.py",
                       "scripts/test/online-raster-lineage_test.py", "scripts/ci/check-online-ci-registration_test.py",
                       "scripts/test/online-engine-registration_test.py", *contour):
            with self.subTest(module=module):
                self.assertEqual(plan.count(module), 1)
        core = subprocess.run(["make", "--no-print-directory", "-n", "test-online-core-runner"],
                              cwd=root, check=True, capture_output=True, text=True, timeout=60).stdout
        for commands in (plan, core):
            self.assertEqual(commands.splitlines().count(
                "cd system/backend && GOWORK=off go test -v ./cmd/online-test-fixture"), 1)
            self.assertEqual(commands.count("-run 'RasterHostedSourcePreparation' -count=1"), 1)
            self.assertNotIn("-run 'RasterHostedSourcePreparation/", commands)
            self.assertIn("scripts/test/compose-public-origin-online_test.py", commands)
            self.assertIn("scripts/test/online-security-owner-fixture_test.py", commands)
        raster_case = "scripts/test/raster-focal-circle-weighted-persistence-online_test.py"
        self.assertIn(raster_case, plan)
        self.assertNotIn(raster_case, core)
        makefile = (root / "Makefile").read_text()
        for owner in ("test-execution-retention-online-runner", "test-execution-events-pagination-runner",
                      "test-quality-online-runner", "test-manager-sgm-local-runner", "test-raster-online-runner"):
            self.assertIn("go test -v ./cmd/online-test-fixture", CHECK.make_target_commands(makefile, owner), owner)
        for owner in ("test-pg-authorization-online-runner", "test-transfer-continuous-online-runner",
                      "test-hdfs-online-runner", "test-manager-online-runner", "test-opengauss-online-runner"):
            self.assertIn("scripts/test/online-engine-registration_test.py",
                          CHECK.make_target_commands(makefile, owner), owner)
        for owner in ("test-vector-topology-online-runner", "test-raster-online-runner"):
            commands = CHECK.make_target_commands((root / "Makefile").read_text(), owner)
            for module in contour:
                self.assertIn(module, commands, owner)
        self.assertEqual(plan.count('python3 scripts/ci/check-online-ci-registration.py --repository'), 1)
        for owner in ("test-raster-tpi-online-runner", "test-workflow-runtime-health-online-runner"):
            commands = CHECK.make_target_commands((root / "Makefile").read_text(), owner)
            self.assertIn("scripts/test/online-gate_test.py", commands)
        self.assertIn("scripts/test/online-raster-lineage_test.py",
                      CHECK.make_target_commands((root / "Makefile").read_text(), "test-raster-tpi-online-runner"))

    def test_platform_owns_the_expensive_shared_checks_once(self):
        root = SCRIPT.parents[2]

        def plan(target, *options):
            return subprocess.run(["make", "--no-print-directory", "-n", target, *options],
                                  cwd=root, check=True, capture_output=True, text=True, timeout=60).stdout

        # The enclosing job may have selected a subset. Probe the default
        # recipe and the scoped recipe separately, without changing the job.
        platform = plan("test-platform-checks", "PLATFORM_ONLINE_TARGETS=")
        execution = plan("test-execution-online-ci-runner")
        scoped = plan("test-platform-checks",
                      "PLATFORM_ONLINE_TARGETS=test-online-registration-unit test-online-dispatcher-unit")
        self.assertEqual(scoped.count("unittest scripts/test/online-gate_test.py"), 1)
        self.assertEqual(scoped.count("unittest scripts/ci/check-online-ci-registration_test.py"), 1)
        for command in ("redis-core-http-online_test.py", "develop-notebook-storage-online_test.py",
                        "TestNotebookCatalogCapabilityProbeRequiresBoundedRequest", "-run WorkflowRuntimeHealth"):
            self.assertNotIn(command, scoped)
        for command in (
            "unittest scripts/test/redis-core-http-online_test.py",
            "unittest scripts/test/develop-notebook-storage-online_test.py",
            "go test ./internal/api -run '^TestNotebookCatalogCapabilityProbeRequiresBoundedRequest$'",
            "unittest scripts/ci/check-online-ci-registration_test.py",
        ):
            with self.subTest(command=command):
                self.assertEqual(platform.count(command), 1)
                self.assertNotIn(command, execution)
        self.assertNotIn("python3 scripts/ci/check-online-ci-registration.py --repository", execution)

    def test_owner_syntax_preflight_fails_before_shared_tests_under_parallel_make(self):
        root = SCRIPT.parents[2]
        makefile = root / 'Makefile'
        source = makefile.read_text()
        owners = ('test-vector-pmtiles-online-runner', 'test-vector-topology-online-runner',
                  'test-node-metrics-online-runner', 'test-transfer-online-runner',
                  'test-manager-online-runner', 'test-highgo-online-runner',
                  'test-execution-online-ci-runner', 'test-platform-administrator-online-runner')
        for owner in owners:
            with self.subTest(owner=owner), tempfile.TemporaryDirectory() as directory:
                commands = CHECK.make_target_commands(source, owner)
                syntax = re.search(r'(?m)^\t@node --check[^\n]*', commands)
                self.assertIsNotNone(syntax)
                script = Path(directory) / syntax.group().split()[-1]
                script.parent.mkdir(parents=True)
                script.write_text('const duplicate = 1; const duplicate = 2;\n')
                result = subprocess.run(['make', '-j', '4', '-f', str(makefile), owner],
                                        cwd=directory, capture_output=True, text=True, timeout=30)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('SyntaxError', result.stderr)
                self.assertNotIn('ModuleNotFoundError', result.stderr)

    def test_geopython_uses_the_platform_curvature_scope_and_full_fallback(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/platform-ci.yml").read_text()
        block = re.split(r"\n  (?=\S)", workflow.split("\n  geopython-workflow-tests:\n", 1)[1], 1)[0]
        steps = block.split("      - name: ")
        scope = next(step for step in steps if "id: geo-scope" in step)
        self.assertIn("run: python3 scripts/test/changed-gate.py --platform-ci", scope)
        self.assertNotIn("continue-on-error", block)
        commands = [step for step in steps if "run: make test-geopython-workflow" in step]
        self.assertEqual(len(commands), 6)
        full = ("!= 'raster-curvature' && steps.geo-scope.outputs.platform_checks != 'raster-histogram'"
                " && steps.geo-scope.outputs.online_suite != 'raster-fixture'"
                " && steps.geo-scope.outputs.geopython_suite != 'operator-metadata'")
        for step, (condition, arguments) in zip(commands, (
            ("== 'raster-curvature'", " GEOPYTHON_WORKFLOW_TEST_ARGS='-k curvature --tb=short'"),
            ("== 'raster-histogram'", " GEOPYTHON_WORKFLOW_TEST_ARGS='-k \"test_raster_compute or test_operator_metadata\" --tb=short'"),
            ("== 'raster-fixture'", " GEOPYTHON_WORKFLOW_TEST_ARGS='-k \"test_online_raster_fixture or test_raster_image_export\" --tb=short'"),
            ("== 'operator-metadata'", " GEOPYTHON_WORKFLOW_TEST_ARGS='-k test_operator_metadata --tb=short'"),
            (full, " GEOPYTHON_WORKFLOW_TEST_ARGS='-k netcdf --tb=short'"),
            (full, ""),
        )):
            field = {"== 'raster-fixture'": "online_suite", "== 'operator-metadata'": "geopython_suite"}.get(
                condition, "platform_checks")
            self.assertIn(f"        if: steps.geo-scope.outputs.{field} {condition}", step.splitlines())
            self.assertIn("        run: make test-geopython-workflow" + arguments, step.splitlines())
            self.assertLess(steps.index(scope), steps.index(step))

    def test_geopython_keeps_four_processes_and_no_crash_retry(self):
        root = SCRIPT.parents[2]
        commands = CHECK.make_target_commands((root / "Makefile").read_text(), "test-geopython-workflow")
        self.assertIn("-n 4 --dist worksteal --max-worker-restart 0", commands)
        self.assertIn("pytest-xdist==3.8.0", (root / "engines/geopython-workflow/requirements-dev.txt").read_text())
        workflow = (root / ".github/workflows/platform-ci.yml").read_text()
        for job in ("platform-consistency", "geopython-workflow-tests"):
            block = re.search(rf"(?ms)^  {job}:\n.*?(?=^  [a-z][a-z0-9-]*:|\Z)", workflow).group()
            self.assertIn("timeout-minutes: 60", block)


if __name__ == "__main__":
    unittest.main()
