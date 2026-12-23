"""Verify target selection and converter smoke checks without changing Docker state."""
import bz2
import os
import hashlib
import importlib.util
import io
import json
import re
import shutil
import ssl
import subprocess
import sys
import tempfile
import unittest
import urllib.error
from unittest.mock import patch
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / 'engines/model3d-workflow/scripts/build-linux-images.sh'


class Model3DAssetDownloadTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location('model3d_asset_download_contract', ROOT / 'engines/model3d-workflow/native_setup.py')
        cls.native = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.native)

    def test_transport_errors_retry_then_reuse_verified_cache(self):
        payload = b'checksum-pinned model3d asset'
        asset = {'url': 'https://assets.invalid/pinned.tar.xz', 'sha512': hashlib.sha512(payload).hexdigest()}
        reset = urllib.error.URLError(ssl.SSLEOFError(8, 'unexpected EOF'))
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(self.native.urllib.request, 'urlopen', side_effect=[reset, reset, io.BytesIO(payload)]) as opened, \
             patch('time.sleep') as sleep, patch('sys.stderr', new_callable=io.StringIO):
            downloaded = self.native.download(asset, Path(directory))
            self.assertEqual(downloaded.read_bytes(), payload)
            self.assertEqual(self.native.download(asset, Path(directory)), downloaded)
            self.assertEqual(opened.call_count, 3)
            self.assertEqual([call.args[0] for call in sleep.call_args_list], [1, 2])

    def test_integrity_http_and_certificate_failures_do_not_retry(self):
        asset = {'url': 'https://assets.invalid/pinned.tar.xz', 'sha256': hashlib.sha256(b'expected').hexdigest()}
        cases = [urllib.error.HTTPError(asset['url'], 404, 'missing', {}, None),
                 urllib.error.URLError(FileNotFoundError('missing local asset')),
                 urllib.error.URLError(ssl.SSLCertVerificationError(1, 'untrusted certificate')),
                 ssl.SSLCertVerificationError(1, 'untrusted certificate'), io.BytesIO(b'wrong bytes')]
        for response in cases:
            if isinstance(response, urllib.error.HTTPError):
                self.addCleanup(response.close)
            with self.subTest(response=type(response).__name__), tempfile.TemporaryDirectory() as directory, \
                 patch.object(self.native.urllib.request, 'urlopen', side_effect=[response]) as opened, \
                 patch('time.sleep') as sleep:
                with self.assertRaises((urllib.error.URLError, ssl.SSLCertVerificationError, RuntimeError)):
                    self.native.download(asset, Path(directory))
                self.assertEqual(opened.call_count, 1)
                sleep.assert_not_called()
                self.assertEqual(list(Path(directory).iterdir()), [])

    def test_transport_retry_is_bounded_and_does_not_publish_partial_bytes(self):
        asset = {'url': 'https://assets.invalid/pinned.tar.xz', 'sha256': '0' * 64}
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(self.native.urllib.request, 'urlopen', side_effect=urllib.error.URLError(ConnectionResetError())) as opened, \
             patch('time.sleep') as sleep, patch('sys.stderr', new_callable=io.StringIO):
            with self.assertRaises(urllib.error.URLError):
                self.native.download(asset, Path(directory))
            self.assertEqual(opened.call_count, 3)
            self.assertEqual(sleep.call_count, 2)
            self.assertEqual(list(Path(directory).iterdir()), [])


class Model3DLinuxImagesTest(unittest.TestCase):
    def test_fontconfig_only_publishes_original_vcpkg_bytes_before_cargo(self):
        converter = ROOT / 'engines/model3d-workflow/docker/converter'
        self.assertIn('python3 /tmp/prepare-fontconfig.py && sh /tmp/prepare-freetype.sh && cargo build --locked',
                      (converter / 'Dockerfile').read_text())
        spec = importlib.util.spec_from_file_location('fontconfig', converter / 'prepare-fontconfig.py')
        helper = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(helper)
        self.assertEqual(helper.SHA512, '8e05cad63cd0c5ca15d1359e19a605912198fcc0ec6ecc11d5a0ef596d72e795cd8128e4d350716e63cbc01612c3807b1455b8153901333790316170c9ef8e75')
        tar = b'original tar bytes'
        packed = subprocess.check_output(['gzip', '-n', '-6', '-c'], input=tar)
        wrapped = bz2.compress(tar)
        helper.TAR_SHA512 = hashlib.sha512(tar).hexdigest()
        helper.TAR_SIZE = len(tar)
        helper.SHA512 = hashlib.sha512(packed).hexdigest()
        run = subprocess.run

        def simulate(cmd, **kwargs):
            if cmd[0] == 'gzip':
                return run(cmd, **kwargs)
            self.assertEqual(cmd[:6], ['curl', '-fsSL', '--proto', '=https', '--proto-redir', '=https'])
            self.assertEqual(cmd[-1], 'https://gitlab.freedesktop.org/fontconfig/fontconfig/-/archive/2.17.1/fontconfig-2.17.1.tar.gz')
            Path(cmd[cmd.index('-o') + 1]).write_bytes(payload)

        for payload in (packed, wrapped):
            with tempfile.TemporaryDirectory() as directory, patch('subprocess.run', side_effect=simulate) as calls:
                cache = Path(directory)
                archive = cache / 'fontconfig-fontconfig-2.17.1.tar.gz'
                helper.prepare(cache)
                self.assertEqual(archive.read_bytes(), packed)
                calls.reset_mock()
                helper.prepare(cache)
                archive.write_bytes(b'corrupt')
                with self.assertRaises(ValueError):
                    helper.prepare(cache)
                calls.assert_not_called()

        for payload in (b'wrong', b'x' * (helper.MAX_BYTES + 1), wrapped[:-1], wrapped + wrapped,
                        wrapped + b'trailing', bz2.compress(tar + b'x'), bz2.compress(tar[:-1] + b'x')):
            with self.subTest(size=len(payload)), tempfile.TemporaryDirectory() as directory, \
                 patch('subprocess.run', side_effect=simulate) as calls:
                with self.assertRaises((ValueError, OSError)):
                    helper.prepare(Path(directory))
                self.assertEqual(calls.call_count, 1)
                self.assertEqual(list(Path(directory).iterdir()), [])

        payload = wrapped
        helper.SHA512 = '0' * 128
        with tempfile.TemporaryDirectory() as directory, patch('subprocess.run', side_effect=simulate):
            with self.assertRaisesRegex(ValueError, 'vcpkg SHA-512'):
                helper.prepare(Path(directory))
            self.assertEqual(list(Path(directory).iterdir()), [])

    def test_freetype_cache_and_official_archive_fallback(self):
        converter = ROOT / 'engines/model3d-workflow/docker/converter'
        docker = (converter / 'Dockerfile').read_text()
        self.assertIn('sh /tmp/prepare-freetype.sh && cargo build --locked', docker)
        script = (converter / 'prepare-freetype.sh').read_text()
        digest = 'fccfaa15eb79a105981bf634df34ac9ddf1c53550ec0b334903a1b21f9f8bf5eb2b3f9476e554afa112a0fca58ec85ab212d674dfd853670efec876bacbe8a53'
        self.assertIn('sha=' + digest, script)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            cache = root / 'downloads'
            cache.mkdir()
            archive = cache / 'freetype-freetype-VER-2-13-3.tar.gz'
            log = root / 'calls'
            probe = root / 'prepare.sh'
            probe.write_text(script.replace(digest, hashlib.sha512(b'pinned').hexdigest()))
            curl = root / 'curl'
            curl.write_text("""#!/bin/sh
set -eu
test "$1 $2 $3 $4 $5 $6" = '-sSL --proto =https --proto-redir =https --max-time'
if test -s "$VCPKG_ROOT/calls"; then test "$7" = "$EXPECTED_TIMEOUT"; else test "$7" = 90; fi
while [ "$1" != -o ]; do shift; done
file=$2
test "$4" = '%{http_code}:%header{retry-after}'
url=$5
echo "$url" >> "$VCPKG_ROOT/calls"
case "$url" in
    https://gitlab.freedesktop.org/freetype/freetype/-/archive/VER-2-13-3/freetype-VER-2-13-3.tar.gz) status=$FIRST ;;
    https://gitlab.freedesktop.org/api/v4/projects/freetype%2Ffreetype/repository/archive.tar.gz\\?sha=VER-2-13-3) status=$SECOND ;;
    *) exit 2 ;;
esac
printf '%s' "$BODY" > "$file"
printf '%s' "$status"
""")
            curl.chmod(0o700)
            sleep = root / 'sleep'
            sleep.write_text('#!/bin/sh\necho "$1" >> "$VCPKG_ROOT/waits"\n')
            sleep.chmod(0o700)
            waits = root / 'waits'
            for first, second, body, calls, ok in [
                ('200', '', 'pinned', 1, True), ('403', '200', 'pinned', 2, True),
                ('404', '200', 'pinned', 2, True), ('403', '404', 'pinned', 2, False),
                ('429:', '200:', 'pinned', 2, True), ('429:12', '200:', 'pinned', 2, True),
                ('429:90', '', 'pinned', 1, False), ('429:invalid', '', 'pinned', 1, False),
                ('429:', '429:', 'pinned', 2, False), ('429:', '200:', 'bad', 2, False),
                ('403', '429:', 'pinned', 2, False), ('500', '', 'pinned', 1, False),
                ('200', '200', 'bad', 1, False),
                ('404', '200', 'bad', 2, False),
            ]:
                with self.subTest(first=first, second=second, body=body):
                    log.write_text('')
                    waits.write_text('')
                    archive.unlink(missing_ok=True)
                    env = dict(os.environ, PATH=f"{root}:{os.environ['PATH']}", VCPKG_ROOT=str(root),
                               FIRST=first, SECOND=second, BODY=body,
                               EXPECTED_TIMEOUT='78' if first == '429:12' else '90')
                    def run():
                        return subprocess.run(['sh', str(probe)], env=env, capture_output=True)
                    result = run()
                    self.assertEqual(result.returncode == 0, ok, result.stderr)
                    self.assertEqual(list(cache.iterdir()), [archive] if ok else [])
                    if ok:
                        self.assertEqual(archive.read_bytes(), b'pinned')
                        self.assertEqual(run().returncode, 0)
                        archive.write_bytes(b'corrupt')
                        self.assertNotEqual(run().returncode, 0)
                    self.assertEqual(len(log.read_text().splitlines()), calls)
                    self.assertEqual(waits.read_text().splitlines(), ['12'] if first == '429:12' else [])
                    if first.startswith('429'):
                        self.assertIn(b'FreeType archive HTTP 429', result.stderr)

    def test_vcpkg_preserves_its_port_url_list_and_verified_download_cache(self):
        source = (ROOT / 'engines/model3d-workflow/docker/converter/Dockerfile').read_text()
        self.assertIn('ENV X_VCPKG_ASSET_SOURCES=clear', source)
        self.assertNotIn('x-script', source)
        self.assertNotIn('x-block-origin', source)
        self.assertIn('--mount=type=cache,target=/opt/vcpkg/downloads', source)
        # A script cache receives only the first URL, so it cannot replace the
        # port's complete, hash-pinned SourceForge mirror list.
        import ast
        tree = ast.parse((ROOT / 'engines/model3d-workflow/native_setup.py').read_text())
        build = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == 'build')
        asset_sources = [keyword.value for node in ast.walk(build) if isinstance(node, ast.Call)
                         for keyword in node.keywords if keyword.arg == 'X_VCPKG_ASSET_SOURCES']
        self.assertEqual(len(asset_sources), 1)
        self.assertEqual(ast.literal_eval(asset_sources[0]), 'clear')
        self.assertNotIn('fetch-asset', (ROOT / 'engines/model3d-workflow/native_setup.py').read_text())

    def test_libgta_overlay_preserves_version_dependencies_and_verified_archive(self):
        converter = ROOT / 'engines/model3d-workflow/docker/converter'
        port = converter / 'vcpkg-overlays/libgta'
        manifest = json.loads((port / 'vcpkg.json').read_text())
        self.assertEqual((manifest['name'], manifest['version'], manifest['port-version']), ('libgta', '1.0.8', 5))
        self.assertEqual(manifest['dependencies'], ['bzip2', 'liblzma', {'name': 'vcpkg-cmake', 'host': True}, 'zlib'])
        dockerfile = (converter / 'Dockerfile').read_text()
        self.assertIn('ENV VCPKG_OVERLAY_PORTS=/opt/addp/vcpkg-overlays', dockerfile)
        self.assertNotIn('ports/libgta/portfile.cmake', dockerfile, 'working-tree edits do not override manifest version ports')
        sha512 = '99ec3d6317c9a12cf440a60bb989cc7a3fe35e0a1da3e65206e5cd52b69fb860850e61ea0f819511ef48ddc87c468c0ded710409990627096738886e1b358423'
        with tempfile.TemporaryDirectory(prefix='addp-libgta-overlay-') as directory:
            root = Path(directory)
            (root / 'source').mkdir()
            (root / 'source/COPYING').write_text('libgta license fixture')
            harness = r'''
set(FIXTURE_ROOT "${CMAKE_CURRENT_LIST_DIR}")
set(PORT libgta)
set(VCPKG_LIBRARY_LINKAGE static)
set(CURRENT_PACKAGES_DIR "${CMAKE_CURRENT_LIST_DIR}/package")
function(vcpkg_download_distfile output)
  cmake_parse_arguments(P "" "FILENAME;SHA512" "URLS" ${ARGN})
  file(WRITE "${FIXTURE_ROOT}/download.json" "${P_URLS}\n${P_FILENAME}\n${P_SHA512}")
  set(${output} "unused-test-archive" PARENT_SCOPE)
endfunction()
function(vcpkg_extract_source_archive output)
  set(${output} "${FIXTURE_ROOT}/source" PARENT_SCOPE)
endfunction()
foreach(stub vcpkg_cmake_configure vcpkg_cmake_install vcpkg_copy_pdbs vcpkg_fixup_pkgconfig)
  function(${stub})
  endfunction()
endforeach()
include("@PORT@")
'''.replace('@PORT@', str(port / 'portfile.cmake'))
            (root / 'check.cmake').write_text(harness)
            result = subprocess.run(['cmake', '-P', str(root / 'check.cmake')], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((root / 'download.json').read_text().splitlines(), [
                'https://marlam.de/gta/releases/libgta-1.0.8.tar.xz', 'libgta-1.0.8.tar.xz', sha512])
            self.assertEqual((root / 'package/share/libgta/copyright').read_text(), 'libgta license fixture')

    def test_product_triplets_build_only_release_and_preserve_target_linkage(self):
        source = (ROOT / 'engines/model3d-workflow/docker/converter/Dockerfile').read_text()
        commands = re.findall(r'^RUN (.*?(?:\\\n.*?)*)(?=\n(?:[^ \n]|\n)|\Z)', source, re.M)
        policies = [command for command in commands if 'VCPKG_BUILD_TYPE release' in command]
        self.assertEqual(len(policies), 1, 'one explicit product Release policy is required')
        command = policies[0].replace('\\\n', '')
        self.assertLess(source.index('VCPKG_BUILD_TYPE release'), source.index('cargo build --locked --release'))
        targets = [('triplets/x64-linux.cmake', 'x64'), ('triplets/community/arm64-linux.cmake', 'arm64')]
        for missing in (None, targets[0][0], targets[1][0]):
            with self.subTest(missing=missing), tempfile.TemporaryDirectory(prefix='addp-product-triplets-') as directory:
                root = Path(directory)
                for name, arch in targets:
                    if name == missing:
                        continue
                    path = root / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text(f'set(VCPKG_TARGET_ARCHITECTURE {arch})\n'
                                    'set(VCPKG_CRT_LINKAGE dynamic)\nset(VCPKG_LIBRARY_LINKAGE static)\n'
                                    'set(VCPKG_CMAKE_SYSTEM_NAME Linux)\n')
                unrelated = root / 'triplets/x64-windows.cmake'
                unrelated.parent.mkdir(parents=True, exist_ok=True)
                unrelated.write_bytes(b'untouched Windows triplet\n')
                result = subprocess.run(['bash', '-c', command], env={**os.environ, 'VCPKG_ROOT': directory},
                                        capture_output=True, text=True, timeout=5)
                if missing:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertFalse((root / missing).exists(), 'missing pinned triplet must not be created')
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    for name, arch in targets:
                        harness = root / 'check.cmake'
                        harness.write_text(f'include("{(root / name).as_posix()}")\n'
                            f'if(NOT VCPKG_TARGET_ARCHITECTURE STREQUAL "{arch}" OR '
                            'NOT VCPKG_CRT_LINKAGE STREQUAL "dynamic" OR '
                            'NOT VCPKG_LIBRARY_LINKAGE STREQUAL "static" OR '
                            'NOT VCPKG_CMAKE_SYSTEM_NAME STREQUAL "Linux" OR '
                            'NOT VCPKG_BUILD_TYPE STREQUAL "release")\n'
                            'message(FATAL_ERROR "product triplet policy differs")\nendif()\n')
                        checked = subprocess.run(['cmake', '-P', str(harness)], capture_output=True, text=True, timeout=10)
                        self.assertEqual(checked.returncode, 0, checked.stderr)
                self.assertEqual(unrelated.read_bytes(), b'untouched Windows triplet\n')

    def test_skp_repair_is_shared_by_ci_runtime_and_product_smoke(self):
        runtime = (ROOT / 'engines/model3d-workflow/docker/runtime/Dockerfile').read_text()
        ci = (ROOT / '.github/workflows/platform-ci.yml').read_text()
        self.assertIn('skp_dependency.py engines/model3d-workflow/skp_materials.py /app/', runtime)
        self.assertIn('RUN python skp_dependency.py prepare', runtime)
        self.assertIn('run: engines/model3d-workflow/.venv/bin/python engines/model3d-workflow/skp_dependency.py prepare', ci)
        smoke = SCRIPT.read_text()
        self.assertIn('SKP distinct embedded pixels smoke passed', smoke)
        self.assertIn('SKP missing and unsupported material smoke passed', smoke)

    def test_compose_inherits_image_owned_native_bindings(self):
        compose = (ROOT / 'docker-compose.runtimes.yml').read_text()
        block = re.search(r'^  model3d-workflow-engine:\n(.*?)(?=^  [a-zA-Z]|\Z)', compose, re.M | re.S).group(1)
        image = (ROOT / 'engines/model3d-workflow/docker/runtime/Dockerfile').read_text()
        bindings = re.findall(r'^ENV ((?:MODEL3D_\w+(?:BIN|PATH)|GDAL_DATA|PROJ_DATA|OSG_LIBRARY_PATH))=', image, re.M)
        self.assertGreaterEqual(len(bindings), 9)
        for key in bindings:
            with self.subTest(binding=key):
                self.assertNotRegex(block, r'(?m)^\s+- ' + key + '=')

    def test_compose_health_consumes_single_readiness_status(self):
        compose = (ROOT / 'docker-compose.runtimes.yml').read_text()
        block = re.search(r'^  model3d-workflow-engine:\n(.*?)(?=^  [a-zA-Z]|\Z)', compose, re.M | re.S).group(1)
        command = json.loads(re.search(r'^\s+test: (\[.*\])$', block, re.M).group(1))
        self.assertEqual(command[:-1], ['CMD', 'python', '-I', '-S', '-c'])
        for body, expected in (({'status': 'healthy'}, 0),
                               ({'status': 'unhealthy'}, 1),
                               ({'status': 'degraded'}, 1),
                               ({}, 1)):
            with self.subTest(body=body):
                setup = (
                    "import http.client, io\n"
                    f"reply = io.StringIO({json.dumps(body)!r})\n"
                    "reply.status = 200\n"
                    "http.client.HTTPConnection.request = lambda *args: None\n"
                    "http.client.HTTPConnection.getresponse = lambda self: reply\n"
                )
                checked = subprocess.run([sys.executable, *command[2:-1], setup + command[-1]],
                                         capture_output=True, text=True)
                self.assertEqual(checked.returncode, expected, checked.stderr)

    def test_linux_assimp_is_built_once_with_failed_stat_regression(self):
        converter = ROOT / 'engines/model3d-workflow/docker/converter'
        source = (converter / 'Dockerfile').read_text()
        runtime = (converter.parent / 'runtime/Dockerfile').read_text()
        self.assertNotIn('assimp-utils', source + runtime)
        self.assertIn('assimp/archive/refs/tags/v5.4.3.tar.gz', source)
        self.assertIn('66dfbaee288f2bc43172440a55d0235dfc7bf885dda6435c038e8000e79582cb', source)
        self.assertIn('sha256sum --check', source)
        self.assertIn('-DBUILD_SHARED_LIBS=OFF', source)
        self.assertIn('assimp_cmd addp-assimp-io-smoke', source)
        self.assertIn('./addp-assimp-io-smoke', source)
        self.assertIn('cp bin/assimp /out/assimp', source)
        self.assertIn('MODEL3D_MESH_CONVERTER_BIN=/opt/addp/model3d-workflow/bin/assimp', runtime)
        patch = (converter / 'patches/assimp-stat-result.patch').read_text()
        self.assertIn('+    if (stat(pFile, &statbuf) != 0)', patch)
        smoke = SCRIPT.read_text()
        self.assertIn("range(32 if format_name == '3ds' else 1)", smoke)
        self.assertIn('856a75ee6a2de1be4e0cf19ed67dd49018d34486c762a115a45c173e30603bd6', smoke)

    def test_tinygltf_overlay_pins_verified_source_and_installs_header(self):
        converter = ROOT / 'engines/model3d-workflow/docker/converter'
        dockerfile = (converter / 'Dockerfile').read_text()
        self.assertIn('COPY engines/model3d-workflow/docker/converter/vcpkg-overlays/ /opt/addp/vcpkg-overlays/', dockerfile)
        self.assertIn('ENV VCPKG_OVERLAY_PORTS=/opt/addp/vcpkg-overlays', dockerfile)
        self.assertLess(dockerfile.index('ENV VCPKG_OVERLAY_PORTS='), dockerfile.index('cargo build'))
        port = converter / 'vcpkg-overlays/tinygltf'
        manifest = json.loads((port / 'vcpkg.json').read_text())
        self.assertEqual(manifest['name'], 'tinygltf')
        self.assertEqual(manifest['version'], '2.9.7')
        self.assertEqual(set(manifest['dependencies']), {'nlohmann-json', 'stb'})
        source = (port / 'portfile.cmake').read_text()
        commit = re.search(r'REF ([0-9a-f]{40})', source).group(1)
        sha512 = re.search(r'SHA512 ([0-9a-f]{128})', source).group(1)
        self.assertEqual(commit, '488a70a3df62a4df1a736e9e56fb8836580c4888')
        archive = os.environ.get('MODEL3D_TINYGLTF_SOURCE_ARCHIVE')
        if archive:
            self.assertEqual(hashlib.sha512(Path(archive).read_bytes()).hexdigest(), sha512)
        with tempfile.TemporaryDirectory(prefix='addp-tinygltf-port-') as directory:
            root = Path(directory)
            original = root / 'source'
            original.mkdir()
            (original / 'tiny_gltf.h').write_text('#include "json.hpp"\n')
            (original / 'LICENSE').write_text('tinygltf license fixture')
            harness = root / 'install.cmake'
            harness.write_text('''
function(vcpkg_from_github)
  cmake_parse_arguments(P "" "OUT_SOURCE_PATH;REPO;REF;SHA512" "" ${ARGN})
  if(NOT P_REPO STREQUAL "syoyo/tinygltf" OR NOT P_REF STREQUAL "''' + commit + '''" OR NOT P_SHA512 STREQUAL "''' + sha512 + '''")
    message(FATAL_ERROR "unverified source coordinates")
  endif()
  set(${P_OUT_SOURCE_PATH} "''' + original.as_posix() + '''" PARENT_SCOPE)
endfunction()
function(vcpkg_replace_string path old new)
  file(READ "${path}" content)
  string(REPLACE "${old}" "${new}" content "${content}")
  file(WRITE "${path}" "${content}")
endfunction()
function(vcpkg_install_copyright)
  cmake_parse_arguments(P "" "" "FILE_LIST" ${ARGN})
  file(INSTALL ${P_FILE_LIST} DESTINATION "${CURRENT_PACKAGES_DIR}/share/tinygltf" RENAME copyright)
endfunction()
set(CURRENT_PACKAGES_DIR "''' + (root / 'package').as_posix() + '''")
include("''' + (port / 'portfile.cmake').as_posix() + '''")
''')
            result = subprocess.run(['cmake', '-P', str(harness)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((root / 'package/include/tiny_gltf.h').read_text(), '#include <nlohmann/json.hpp>\n')
            self.assertEqual((root / 'package/share/tinygltf/copyright').read_text(), 'tinygltf license fixture')

    def test_product_context_and_cache_include_version_and_native_build_inputs(self):
        converter = ROOT / 'engines/model3d-workflow/docker/converter'
        self.assertIn('!engines/model3d-workflow/native-assets.json', (converter / 'Dockerfile.dockerignore').read_text())
        self.assertIn('!engines/model3d-workflow/docker/converter/**', (converter / 'Dockerfile.dockerignore').read_text())
        self.assertIn('!common-python/addp_common/**', (converter.parent / 'runtime/Dockerfile.dockerignore').read_text())
        builder = (ROOT / 'scripts/build/build-images.sh').read_text()
        block = builder[builder.index('        model3d-workflow-engine)'):builder.index('        pointcloud-workflow-engine|document-workflow-engine)')]
        for extension in ('*.json', '*.lock', '*.cpp', '*.cmake', '*.dockerignore', '*.fbx'):
            self.assertIn(extension, block)

    def test_fbx_fixtures_bind_static_positive_and_legacy_negative(self):
        fixture = ROOT / 'engines/model3d-workflow/tests/fixtures/mesh'
        static = (fixture / 'static-two-triangles.fbx').read_bytes()
        self.assertEqual(len(static), 13740)
        self.assertEqual(hashlib.sha256(static).hexdigest(),
                         '7d585849dadf512d973a0262bd1ef9bc6e1d105b15596e99b50cdb864d06ef30')
        self.assertTrue(static.startswith(b'Kaydara FBX Binary  \x00\x1a\x00'))
        self.assertEqual(int.from_bytes(static[23:27], 'little'), 7400)
        smoke = SCRIPT.read_text()
        self.assertIn('/fixture/mesh/static-two-triangles.fbx', smoke)
        self.assertIn(hashlib.sha256(static).hexdigest(), smoke)
        self.assertIn('Legacy FBX with missing layer indices was accepted', smoke)
        self.assertIn('UNSUPPORTED_MODEL_SOURCE', smoke)
        self.assertIn('fbx_model.py', (ROOT / 'engines/model3d-workflow/docker/runtime/Dockerfile').read_text())
        box = (fixture / 'box.fbx').read_bytes()
        self.assertEqual(len(box), 17200)
        self.assertEqual(hashlib.sha256(box).hexdigest(),
                         'ad2d79fe89d4d646bc7930dc952eb28e69976a321b387bf7851ecd3f37e667f8')
        self.assertTrue(box.startswith(b'Kaydara FBX Binary  \x00\x1a\x00'))
        self.assertEqual(hashlib.sha256((fixture / 'LICENSE-assimp.txt').read_bytes()).hexdigest(),
                         '147874443d242b4e2bae97036e26ec9d6b37f706174c1bd5ecfcc8c1294cef51')

    def run_build(self, architecture, platform=None, fail_build=False):
        with tempfile.TemporaryDirectory(prefix='addp-model3d-build-') as temporary:
            root = Path(temporary)
            path = root / 'engines/model3d-workflow/scripts/build-linux-images.sh'
            path.parent.mkdir(parents=True)
            shutil.copy2(SCRIPT, path)
            bin_dir = root / 'bin'
            bin_dir.mkdir()
            for name, source in {
                'uname': '#!/bin/bash\nprintf "%s\\n" "$ADDP_TEST_ARCH"\n',
                'docker': '#!/bin/bash\nprintf "%s\\n" "$*" >> "$ADDP_TEST_TRACE"\n'
                          'if [ "$1" = run ] && [ "$2" = -i ]; then cat > "$ADDP_TEST_SMOKE"; fi\n'
                          '[ "$1" != build ] || [ "$ADDP_TEST_BUILD_FAIL" != 1 ]\n',
            }.items():
                command = bin_dir / name
                command.write_text(source)
                command.chmod(0o755)
            env = dict(os.environ, PATH=f'{bin_dir}:{os.environ["PATH"]}',
                       ADDP_TEST_ARCH=architecture, ADDP_TEST_TRACE=str(root / 'trace'),
                       ADDP_TEST_SMOKE=str(root / 'smoke.py'),
                       ADDP_TEST_BUILD_FAIL='1' if fail_build else '0')
            for key in ('MODEL3D_DOCKER_PLATFORM', 'MODEL3D_CONVERTER_IMAGE', 'MODEL3D_RUNTIME_IMAGE'):
                env.pop(key, None)
            if platform:
                env['MODEL3D_DOCKER_PLATFORM'] = platform
            result = subprocess.run(['bash', str(path)], env=env, capture_output=True, text=True)
            trace = (root / 'trace').read_text() if (root / 'trace').exists() else ''
            if (root / 'smoke.py').exists():
                compile((root / 'smoke.py').read_text(), str(root / 'smoke.py'), 'exec')
            return result, trace

    def test_native_architecture_drives_both_images_and_all_smoke_checks(self):
        for architecture, target in (('x86_64', 'amd64'), ('aarch64', 'arm64'), ('arm64', 'arm64')):
            with self.subTest(architecture=architecture):
                result, trace = self.run_build(architecture)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(trace.count(f'build --platform linux/{target}'), 2)
                self.assertIn(f'addp/model3d-converter:linux-{target}', trace)
                self.assertIn(f'addp/model3d-workflow:linux-{target}', trace)
                self.assertIn('IfcConvert', trace)
                self.assertIn('--entrypoint python', trace)
                self.assertIn('/fixture/model.osgb:ro', trace)
                self.assertIn('/tests/fixtures/mesh:/fixture/mesh:ro', trace)
                self.assertIn('run -i --rm --network none', trace)


    def test_invalid_platforms_reject_before_docker(self):
        for target in ('linux/386', 'windows/amd64', 'linux/amd64,linux/arm64'):
            result, trace = self.run_build('x86_64', target)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(trace, '')

    def test_converter_build_failure_prevents_runtime_build_and_smoke_checks(self):
        result, trace = self.run_build('x86_64', fail_build=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(trace.count('build --platform'), 1)
        self.assertNotIn('run --rm', trace)


if __name__ == '__main__':
    unittest.main()
