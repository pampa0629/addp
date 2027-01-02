ARG CONVERTER_IMAGE=addp/model3d-converter:linux-arm64
ARG PYTHON_IMAGE=python:3.12-slim-trixie
FROM ${CONVERTER_IMAGE} AS converter

FROM ${PYTHON_IMAGE}

ENV PYTHONDONTWRITEBYTECODE=1
ENV PYTHONUNBUFFERED=1
ENV MODEL3D_CONVERTER_BIN=/opt/addp/model3d-workflow/bin/_3dtile
ENV MODEL3D_MESH_CONVERTER_BIN=/opt/addp/model3d-workflow/bin/assimp
ENV MODEL3D_IFC_CONVERTER_BIN=/opt/addp/model3d-workflow/bin/IfcConvert
ENV MODEL3D_BLENDER_BIN=/usr/bin/blender
ENV MODEL3D_MAX_ADDON_PATH=/opt/addp/model3d-workflow/max-importer/source
ENV MODEL3D_GAUSSIAN_SPLAT_NODE_BIN=/usr/bin/node
ENV GDAL_DATA=/opt/addp/model3d-workflow/bin/gdal
ENV PROJ_DATA=/opt/addp/model3d-workflow/bin/proj
ENV OSG_LIBRARY_PATH=/opt/addp/model3d-workflow/bin/osgPlugins-3.6.5
ENV PORT=8101

WORKDIR /app

RUN sed -i 's|http://deb.debian.org|https://deb.debian.org|g' /etc/apt/sources.list.d/debian.sources \
  && apt-get -o Acquire::Retries=3 update && apt-get -o Acquire::Retries=3 install -y --no-install-recommends \
    blender=4.3.2+dfsg-2 python3-numpy=1:2.2.4+ds-1 \
    ca-certificates libarchive13t64 libgl1 libglu1-mesa libx11-6 libxrandr2 libxi6 libxxf86vm1 nodejs npm \
  && rm -rf /var/lib/apt/lists/*

COPY engines/model3d-workflow/requirements.txt /app/requirements.txt
COPY common-python/pyproject.toml /tmp/addp-common-pyproject.toml
RUN python - <<'PY'
import tomllib
from pathlib import Path

project = tomllib.loads(Path("/tmp/addp-common-pyproject.toml").read_text())
Path("/tmp/addp-common-requirements.txt").write_text(
    "\n".join(project["project"]["dependencies"]) + "\n"
)
PY
RUN python -m pip install --no-cache-dir --upgrade pip \
  && python -m pip install --no-cache-dir \
    -r /tmp/addp-common-requirements.txt \
    -r /app/requirements.txt
RUN python -m pip install --no-cache-dir --upgrade setuptools

COPY common-python/README.md /common-python/README.md
COPY common-python/pyproject.toml /common-python/pyproject.toml
COPY common-python/addp_common/ /common-python/addp_common/
RUN python -m pip install --no-cache-dir --no-build-isolation --no-deps /common-python \
  && rm -rf /common-python

COPY engines/model3d-workflow/skp_dependency.py engines/model3d-workflow/skp_materials.py /app/
RUN python skp_dependency.py prepare

COPY engines/model3d-workflow/package.json engines/model3d-workflow/package-lock.json /app/
RUN npm ci --omit=dev

COPY engines/model3d-workflow/blender_setup.py engines/model3d-workflow/blender-assets.json engines/model3d-workflow/native_setup.py /app/
RUN python blender_setup.py install-addon /opt/addp/model3d-workflow/max-importer
COPY engines/model3d-workflow/api_server.py engines/model3d-workflow/operators.py engines/model3d-workflow/photogrammetry.py engines/model3d-workflow/building_model.py engines/model3d-workflow/building_texture.py engines/model3d-workflow/building_facade.py engines/model3d-workflow/building_roof.py engines/model3d-workflow/glb_validation.py engines/model3d-workflow/gltf_model.py engines/model3d-workflow/fbx_model.py engines/model3d-workflow/exchange_model.py engines/model3d-workflow/obj_model.py engines/model3d-workflow/skp_converter.py engines/model3d-workflow/max_converter.py engines/model3d-workflow/create_ksplat.mjs /app/
COPY engines/model3d-workflow/terrain_model.py engines/model3d-workflow/aerial_model.py engines/model3d-workflow/scene_compose.py engines/model3d-workflow/scene_polygons.py engines/model3d-workflow/vehicle_model.py engines/model3d-workflow/tree_model.py engines/model3d-workflow/road_model.py /app/
COPY engines/model3d-workflow/gim_reader.py /app/
RUN python -I -c 'import sys; sys.path.insert(0, "/app"); import gim_reader; assert gim_reader.available()'
COPY engines/model3d-workflow/glb_viewer.py engines/model3d-workflow/viewer.html /app/
RUN python -c 'import glb_viewer as v; assert v.available() and v.import_map()'
COPY engines/model3d-workflow/assets/vehicles.glb engines/model3d-workflow/assets/foliage.png /app/assets/
COPY engines/model3d-workflow/tests/fixtures/max/ /app/max-fixture/
COPY --from=converter /opt/addp/model3d-workflow/bin/ /opt/addp/model3d-workflow/bin/

EXPOSE 8101
CMD ["python", "api_server.py"]
