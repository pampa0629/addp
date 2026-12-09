FROM python:3.12-slim-trixie@sha256:05cda9777409a9c3ffddd94a4c476b79f0769a0b4857f0c7ed9226b6800b0d6f AS base
RUN sed -i 's|http://deb.debian.org|https://deb.debian.org|g' /etc/apt/sources.list.d/debian.sources

FROM base AS build
RUN apt-get -o Acquire::Retries=4 update && apt-get -o Acquire::Retries=4 install -y --no-install-recommends \
    ca-certificates curl cmake g++ make libfreetype-dev libgdal-dev libjpeg-dev \
    libpcre2-dev libpng-dev libpq-dev libproj-dev
RUN curl -fsSL --retry 3 https://codeload.github.com/MapServer/MapServer/tar.gz/refs/tags/rel-8-6-6 -o /tmp/mapserver.tar.gz \
    && echo '2a0ede5e4ba88abe10b52f04820a0070adafd60133f9f1a8eaca777ae6d4a135  /tmp/mapserver.tar.gz' | sha256sum -c - \
    && mkdir /tmp/src && tar -xzf /tmp/mapserver.tar.gz --strip-components=1 -C /tmp/src \
    && cmake -S /tmp/src -B /tmp/build -DCMAKE_BUILD_TYPE=Release \
       -DWITH_POSTGIS=ON -DWITH_WMS=ON -DWITH_WFS=OFF -DWITH_WCS=OFF \
       -DWITH_PROTOBUFC=OFF -DWITH_FCGI=OFF -DWITH_GIF=OFF \
       -DWITH_CAIRO=OFF -DWITH_GEOS=OFF -DWITH_HARFBUZZ=OFF -DWITH_FRIBIDI=OFF \
    && cmake --build /tmp/build --target mapserv --parallel "$(nproc)" \
    && mkdir /opt/mapserver \
    && cp -a /tmp/build/mapserv /tmp/build/libmapserver.so.* /opt/mapserver/ \
    && cp /tmp/src/LICENSE.md /opt/mapserver/

FROM base
RUN apt-get -o Acquire::Retries=4 update && apt-get -o Acquire::Retries=4 install -y --no-install-recommends \
    apache2 ca-certificates libfreetype6 libgdal36 libjpeg62-turbo libpcre2-8-0 \
    libpcre2-posix3 libpng16-16t64 libpq5 libproj25 proj-data \
    && rm -rf /var/lib/apt/lists/* \
    && a2enmod cgid && a2disconf serve-cgi-bin \
    && printf 'Listen 8080\n' > /etc/apache2/ports.conf \
    && rm /etc/apache2/sites-enabled/000-default.conf
COPY --from=build /opt/mapserver /opt/mapserver
RUN echo /opt/mapserver > /etc/ld.so.conf.d/mapserver.conf && ldconfig \
    && /opt/mapserver/mapserv -v | grep 'MapServer version 8.6.6.*SUPPORTS=WMS_SERVER.*INPUT=POSTGIS'
COPY apache.conf /etc/apache2/conf-enabled/addp-mapserver.conf
COPY mapserver.conf /etc/mapserver.conf
COPY --chmod=755 wms.py /usr/local/libexec/addp-mapserver
COPY --chmod=755 entrypoint.sh /usr/local/bin/addp-mapserver-entrypoint
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/addp-mapserver-entrypoint"]
