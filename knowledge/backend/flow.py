"""Knowledge PDF index and citation service. No public API, grants or storage credentials."""

from dataclasses import dataclass
from hashlib import sha256
from math import isfinite
from typing import Literal, NamedTuple, Protocol
from uuid import UUID, uuid4

from addp_common.auth import AuthorizationContext
from addp_common.client.inference import EmbeddingInput, InferenceClient
from document_ingest import parse_document_text
from format_facts import FormatFacts
from psycopg.types.json import Jsonb
from index_delivery import Delivery, recover_writes
from search import IndexTaskFailed
from search_revision import search_revision as build_search_revision

PARSER_VERSION = "knowledge-pdf-reader/v1"
TEXT_PARSER_VERSION = "knowledge-text-parser/v1"
NORMALIZATION_PROFILE = "weknora-canonical-text/v1"


class SourceVersionChanged(Exception):
    """An authorized source no longer matches its indexed snapshot."""


@dataclass(frozen=True)
class Document:
    tenant: int
    library: int
    engine: int
    item: int

    @property
    def key(self):
        return self.tenant, self.library, self.engine, self.item


@dataclass(frozen=True)
class Citation:
    document: Document
    generation: UUID
    part: int


@dataclass(frozen=True)
class Hit:
    citation: Citation
    text: str
    page: int | None
    # Some PDF readers can identify the source page and quote but cannot
    # provide a text rectangle. Preserve that native page-only citation
    # instead of fabricating a full-page rectangle.
    bbox: tuple[float, ...] | None
    location: dict


@dataclass(frozen=True)
class SearchScopePage:
    hits: list[Hit]
    next_offset: int
    exhausted: bool
    stale_index: bool = False


class Active(NamedTuple):
    generation: UUID
    digest: str
    source_format: str
    profile: str
    version: int | None
    deployment: str | None


class Access(Protocol):
    """Bound to one request. No cached decisions, delegated reads or service fallback."""

    user: AuthorizationContext

    async def require_library(self, doc: Document, operation: Literal["index", "read"]) -> None: ...

    async def authorize_document(self, doc: Document, allowed_formats) -> str:
        """Recheck Meta catalog visibility without reading source bytes."""
        ...

    async def index_snapshot(self, doc: Document, source_format: str) -> tuple[bytes, str | None]:
        """Bind Git files to the blob of the exact bytes being published."""
        ...

    async def check_source_read(self, doc: Document, source_format: str) -> str | None:
        """Observe current source read authorization without opening bytes."""
        ...

    async def current_digest(self, doc: Document, operation: Literal["index", "read"]) -> str:
        """Recheck action, current content grant and protection, or raise PermissionError."""
        ...

    async def current_digest_for(self, doc: Document, operation: Literal["index", "read"], allowed_formats) -> str:
        ...

    async def read(self, doc: Document, operation="read") -> bytes:
        """Check current user at storage access and return only the exact PDF."""
        ...

    async def read_for(self, doc: Document, operation, allowed_formats) -> bytes:
        ...

    async def lock_publication(self, db, doc: Document) -> None:
        """Recheck mutable local facts in the transaction that activates the generation."""
        ...

    async def require_unlink(self, doc: Document) -> None:
        """Check library management independently of content access."""
        ...

    async def require_protected_generation(self, doc: Document, generation: UUID) -> None:
        """Verify the generation still matches the active Security projection."""
        ...


def require_user(access: Access, doc: Document):
    user = access.user
    if (
        user.principal_type != "user"
        or user.context_type != "tenant"
        or user.token_type != "first_party_access_token"
        or user.tenant_id != doc.tenant
        or user.principal_id <= 0
        or any(type(v) is not int or v <= 0 for v in doc.key)
    ):
        raise PermissionError("unavailable document")


MATCH = "tenant=%s AND library=%s AND engine=%s AND item=%s"


async def parse_index_parts(parser, doc, source_format, source_data, digest, check, protect):
    """Parse one authorized snapshot and bind its protected citations, without publishing."""
    async def read_authorized_source():
        return source_data

    if source_format == "pdf":
        parts = await parser(check, read_authorized_source, digest)
    else:
        parts = parse_document_text(
            source_data,
            digest,
            FormatFacts(source_format, "document", "single"),
        )
        await check()
    if protect is not None:
        parts = await protect(
            doc,
            parts,
            "index",
            PARSER_VERSION if source_format == "pdf" else TEXT_PARSER_VERSION,
            NORMALIZATION_PROFILE,
        )
    if not parts:
        raise ValueError("empty document")
    for part in parts:
        loc = part["location"]
        if not part["text"].strip() or loc["type"] != source_format or loc["source_hash"] != digest:
            raise ValueError("unbound document citation")
        if source_format == "pdf":
            bbox = loc.get("bbox")
            if (
                type(loc["page"]) is not int
                or loc["page"] < 1
                or (
                    bbox is not None
                    and (
                        len(bbox) != 4
                        or not 0 <= bbox[0] < bbox[2] <= 1
                        or not 0 <= bbox[1] < bbox[3] <= 1
                    )
                )
            ):
                raise ValueError("unbound PDF citation")
        elif (
            type(loc.get("line_start")) is not int
            or type(loc.get("line_end")) is not int
            or loc["line_start"] < 1
            or loc["line_end"] < loc["line_start"]
        ):
            raise ValueError("unbound text citation")
    return parts


class Knowledge:
    def __init__(self, db, parser, inference: InferenceClient | None, profile: str, index):
        self.db, self.parser, self.inference = db, parser, inference
        self.profile, self.index = profile, index
        if bool(profile) != (inference is not None):
            raise ValueError("inconsistent inference configuration")
        if not db.autocommit:
            raise ValueError("publication and withdrawal must be independently committed")

    async def _active(self, doc):
        row = await (
            await self.db.execute(
                f"SELECT generation,digest,source_format,profile,model_version,deployment FROM pdf_generation "
                f"WHERE {MATCH} AND state='active'",
                doc.key,
            )
        ).fetchone()
        return Active(*row) if row else None

    @staticmethod
    def _validate_parts(parts):
        # JSONB is written by Knowledge, but a partial migration or damaged row
        # must never turn into an uncaught TypeError during search or citation.
        if not isinstance(parts, list):
            raise ValueError("invalid generation parts")
        for part in parts:
            if (
                not isinstance(part, dict)
                or not isinstance(part.get("text"), str)
                or not part["text"].strip()
                or not isinstance(part.get("location"), dict)
            ):
                raise ValueError("invalid generation parts")
            location = part["location"]
            location_type = location.get("type")
            if location_type is not None and location_type not in ("pdf", "text", "markdown"):
                raise ValueError("invalid generation location type")
            if "page" in location and (
                type(location["page"]) is not int or location["page"] < 1
            ):
                raise ValueError("invalid generation page")
            if "bbox" in location:
                bbox = location["bbox"]
                if (
                    not isinstance(bbox, (list, tuple))
                    or len(bbox) != 4
                    or any(
                        type(value) not in (int, float)
                        or not isfinite(value)
                        or not 0 <= value <= 1
                        for value in bbox
                    )
                    or not bbox[0] < bbox[2]
                    or not bbox[1] < bbox[3]
                ):
                    raise ValueError("invalid generation bounding box")
            if "line_start" in location or "line_end" in location:
                if (
                    type(location.get("line_start")) is not int
                    or type(location.get("line_end")) is not int
                    or location["line_start"] < 1
                    or location["line_end"] < location["line_start"]
                ):
                    raise ValueError("invalid generation line range")
            if location_type == "pdf" and type(location.get("page")) is not int:
                raise ValueError("PDF citation page is required")
            if location_type in ("text", "markdown") and (
                type(location.get("line_start")) is not int
                or type(location.get("line_end")) is not int
            ):
                raise ValueError("text citation line range is required")
        return parts

    @staticmethod
    async def _require_protection(access, doc, generation):
        if getattr(getattr(access, "protection", None), "enabled", False):
            verifier = getattr(access, "require_protected_generation", None)
            if verifier is None:
                raise PermissionError("protected generation verifier unavailable")
            await verifier(doc, generation)

    async def _require_active_generation(
        self, access, doc, generation, source_format="pdf", *, verify_protection=True
    ):
        # Recheck request-scoped membership and generation state without
        # reopening the business source.  The caller must have already
        # established the source snapshot when this boundary is used.
        await access.require_library(doc, "read")
        if await access.authorize_document(doc, (source_format,)) != source_format:
            raise PermissionError("source format changed")
        if not await (
            await self.db.execute(
                f"SELECT 1 FROM pdf_generation WHERE {MATCH} AND generation=%s AND state='active'",
                (*doc.key, generation),
            )
        ).fetchone():
            raise PermissionError("inactive generation")
        if verify_protection:
            await self._require_protection(access, doc, generation)

    async def _parts(self, access, doc, active, *, source_verified=False):
        # Load plaintext only after live checks, even for an existing citation.
        if source_verified:
            await self._require_active_generation(
                access, doc, active.generation, active.source_format, verify_protection=False
            )
        else:
            await self._require(
                access, doc, active.generation, active.digest, "active", active.source_format
            )
            await self._require_protection(access, doc, active.generation)
        row = await (
            await self.db.execute(
                f"SELECT parts FROM pdf_generation WHERE {MATCH} AND generation=%s AND state='active'",
                (*doc.key, active.generation),
            )
        ).fetchone()
        if not row:
            raise PermissionError("inactive generation")
        return self._validate_parts(row[0])

    async def _current_digest(self, access, doc, operation, source_format):
        if source_format == "pdf":
            return await access.current_digest(doc, operation)
        return await access.current_digest_for(doc, operation, (source_format,))

    async def _require(self, access, doc, generation, digest, state, source_format="pdf"):
        action = "index" if state == "building" else "read"
        if await self._current_digest(access, doc, action, source_format) != digest:
            raise SourceVersionChanged
        if not await (
            await self.db.execute(
                f"SELECT 1 FROM pdf_generation WHERE {MATCH} AND generation=%s AND state=%s",
                (*doc.key, generation, state),
            )
        ).fetchone():
            raise PermissionError("inactive document")

    async def _vectors(self, doc, texts, check):
        response = await self.inference.embed(
            tenant_id=doc.tenant,
            model_profile_id=self.profile,
            before_send=check,
            inputs=[EmbeddingInput(modality="text", text=text) for text in texts],
        )
        if (
            response.dimension != self.index.dimensions
            or len(response.vectors) != len(texts)
            or not response.deployment_id
            or response.profile_version <= 0
            or any(
                len(v) != response.dimension or not all(map(isfinite, v)) or not any(v)
                for v in response.vectors
            )
        ):
            raise ValueError("inconsistent embeddings")
        return response

    async def changed_git_blob(
        self, access: Access, doc: Document, generation: UUID, source_format: str
    ) -> str | None:
        """Return the version to rebuild, or None when the active index matches."""
        require_user(access, doc)
        await access.require_library(doc, "index")
        await self._require_protection(access, doc, generation)
        blob = await access.check_source_read(doc, source_format)
        if not blob:
            raise PermissionError("expected a Git source")
        # Check the binding after the remote probe. A concurrent replacement
        # must never turn this request into a refresh of the newer generation.
        await access.require_library(doc, "index")
        row = await (
            await self.db.execute(
                f"SELECT git_blob FROM pdf_generation WHERE {MATCH} "
                "AND generation=%s AND source_format=%s AND state='active'",
                (*doc.key, generation, source_format),
            )
        ).fetchone()
        if not row:
            raise SourceVersionChanged
        return None if row[0] == blob else blob

    async def _link(
        self, access: Access, doc: Document, source_format: str, *,
        replacing: UUID | None = None, expected_blob: str | None = None,
    ) -> UUID:
        require_user(access, doc)
        return await self._build(access, doc, source_format, uuid4(), replacing, expected_blob)

    async def _build(self, access, doc, source_format, generation, replacing, expected_blob, *, fence=None):
        # Read one authorized source snapshot for this association.  The
        # parser may request the payload repeatedly, but those requests must
        # reuse the same bytes.  Boundary checks below still revalidate the
        # current source digest and generation before publication.
        source_data, git_blob = await access.index_snapshot(doc, source_format)
        if expected_blob is not None and git_blob != expected_blob:
            raise SourceVersionChanged
        await recover_writes(self.db, self.index, doc)
        digest = sha256(source_data).hexdigest()
        predecessor = None
        git_link = generation if git_blob else None
        async with self.db.transaction():
            if fence is not None:
                await fence(self.db, "reserve")
            if replacing is not None and git_blob:
                # Only a known Git link can survive a failed refresh. Legacy
                # imports without a link still use the initial replacement path.
                row = await (await self.db.execute(
                    f"SELECT git_link FROM pdf_generation WHERE {MATCH} AND generation=%s "
                    "AND state='active' AND source_format=%s FOR UPDATE",
                    (*doc.key, replacing, source_format),
                )).fetchone()
                if not row:
                    raise SourceVersionChanged
                if row[0] is not None:
                    predecessor, git_link = replacing, row[0]
            if replacing is not None and predecessor is None:
                old = await self.db.execute(
                    f"UPDATE pdf_generation SET state='retired',parts=NULL "
                    f"WHERE {MATCH} AND generation=%s AND state='active'",
                    (*doc.key, replacing),
                )
                if old.rowcount != 1:
                    if expected_blob is not None:
                        raise SourceVersionChanged
                    raise PermissionError("stale replacement")
            await self.db.execute(
                "INSERT INTO pdf_generation (tenant,library,engine,item,generation,digest,source_format,"
                "state,profile,git_blob,git_link,git_predecessor) "
                "VALUES (%s,%s,%s,%s,%s,%s,%s,'building',%s,%s,%s,%s)",
                (*doc.key, generation, digest, source_format, self.profile if source_format == "pdf" else "",
                 git_blob, git_link, predecessor),
            )

        async def check():
            await self._require(access, doc, generation, digest, "building", source_format)

        write_pending = False
        try:
            parts = await parse_index_parts(
                self.parser, doc, source_format, source_data, digest, check, getattr(access, "protect_parts", None)
            )
            model = None
            if self.inference is not None and source_format == "pdf":
                await check()
                model = await self._vectors(doc, [p["text"] for p in parts], check)
            await check()
            delivery = Delivery(self.db, self.index, generation, "write")
            if not await delivery.reserve(doc):
                raise PermissionError("generation is not writable")
            write_pending = True
            try:
                await self.index.write(doc, generation, parts, model.vectors if model else None,
                                       submitted=delivery.submitted)
            except IndexTaskFailed:
                write_pending = False
                raise
            write_pending = False
            protection_metadata = getattr(access, "last_protection_metadata", None)
            protection = getattr(access, "protection", None)
            if protection is not None and protection.enabled:
                # Changes published during the external write must reach the
                # local projection before lock_publication checks the binding.
                await protection.sync(doc.tenant)
            await check()
            async with self.db.transaction():
                if fence is not None:
                    # Lock the execution before any generation to match renewal and expiry.
                    await fence(self.db, "reserve")
                if protection is not None and protection.enabled:
                    if not isinstance(protection_metadata, dict):
                        raise PermissionError("protected generation binding is missing")
                    await self.db.execute(
                        "INSERT INTO knowledge_generation_protection "
                        "(generation,text_snapshot_hash,parser_version,normalization_profile,projection_id,protection_revision) "
                        "VALUES (%s,%s,%s,%s,%s,%s)",
                        (
                            generation,
                            protection_metadata["text_snapshot_hash"],
                            protection_metadata["parser_version"],
                            protection_metadata["normalization_profile"],
                            protection_metadata["projection_id"],
                            protection_metadata["protection_revision"],
                        ),
                    )
                if predecessor is not None:
                    # CAS after all remote work. Roll back retirement on any
                    # failure, including the final membership/protection check.
                    old = await self.db.execute(
                        f"UPDATE pdf_generation SET state='retired',parts=NULL "
                        f"WHERE {MATCH} AND generation=%s AND state='active' AND git_link=%s",
                        (*doc.key, predecessor, git_link),
                    )
                    if old.rowcount != 1:
                        raise SourceVersionChanged
                result = await self.db.execute(
                    "UPDATE pdf_generation SET state='active',git_predecessor=NULL,model_version=%s,deployment=%s,parts=%s "
                    "WHERE generation=%s AND state='building'",
                    (
                        model.profile_version if model else None,
                        model.deployment_id if model else None,
                        Jsonb(parts),
                        generation,
                    ),
                )
                if not result.rowcount:
                    raise PermissionError("superseded publication")
                # Check after any generation lock wait. A denial rolls back both
                # activation and its protection binding before either is visible.
                await access.lock_publication(self.db, doc)
        finally:
            if write_pending:
                # Neither a broken HTTP exchange nor cancellation proves the
                # remote task has stopped. Keep its durable writer barrier.
                await delivery.reject(doc, unresolved=True)
            else:
                await self.db.execute(
                    "UPDATE pdf_generation SET writer_open=false, "
                    "state=CASE WHEN state='building' THEN 'failed' ELSE state END, "
                    "failure_code=CASE WHEN state='building' THEN COALESCE(failure_code, 'publication_failed') ELSE failure_code END "
                    "WHERE generation=%s",
                    (generation,),
                )
        return generation

    async def link(
        self, access: Access, doc: Document, *, replacing: UUID | None = None, expected_blob: str | None = None
    ) -> UUID:
        return await self._link(access, doc, "pdf", replacing=replacing, expected_blob=expected_blob)

    async def link_text(
        self, access: Access, doc: Document, source_format: str, *,
        replacing: UUID | None = None, expected_blob: str | None = None,
    ) -> UUID:
        if source_format not in ("text", "markdown"):
            raise PermissionError("unsupported text format")
        if hasattr(access, "text_format") and await access.text_format(doc) != source_format:
            raise PermissionError("source format changed")
        return await self._link(access, doc, source_format, replacing=replacing, expected_blob=expected_blob)

    async def search(
        self, access: Access, doc: Document, query: str, allowed_formats=("pdf",)
    ) -> list[Hit]:
        require_user(access, doc)
        await access.require_library(doc, "read")
        row = await self._active(doc)
        if not row:
            return []
        generation, digest, source_format, profile, version, deployment = row
        if source_format not in allowed_formats:
            return []
        try:
            await self._require(access, doc, generation, digest, "active", source_format)
        except PermissionError:
            return []
        # Text is available in both index formats. Never mix incompatible embedding spaces.
        vector = None
        if profile and self.inference is not None:
            if profile != self.profile:
                raise ValueError("reindex after profile change")
            model = await self._vectors(
                doc, [query], lambda: self._require(
                    access, doc, generation, digest, "active", source_format
                )
            )
            if (model.profile_version, model.deployment_id) != (version, deployment):
                raise ValueError("reindex after model change")
            vector = model.vectors[0]
            await self._require(access, doc, generation, digest, "active", source_format)
        ids = await self.index.search(doc, generation, query, vector)
        # No candidates need plaintext. Keep the final source and generation check even on a miss.
        parts = await self._parts(access, doc, row) if ids else ()
        allowed = {f"{generation.hex}_{i}": i for i in range(len(parts))}
        hits = []
        for candidate in ids:
            if candidate not in allowed:
                raise PermissionError("unexpected index candidate")
            i = allowed[candidate]
            part = parts[i]
            loc = part["location"]
            hits.append(
                Hit(
                    Citation(doc, generation, i),
                    part["text"],
                    loc.get("page"),
                    tuple(loc["bbox"]) if loc.get("bbox") is not None else None,
                    loc,
                )
            )
        await self._require(access, doc, generation, digest, "active", source_format)
        if hits:
            await self._require_protection(access, doc, generation)
        return hits

    async def _verify_search_source(self, access, doc, generation, source_format, git_blob):
        # The same checks guard both plaintext loading and result delivery.
        if await access.authorize_document(doc, (source_format,)) != source_format:
            raise PermissionError("source format changed")
        await self._require_protection(access, doc, generation)
        if await access.check_source_read(doc, source_format) != git_blob:
            # Includes pre-migration Git generations with no trusted blob.
            raise SourceVersionChanged

    async def _search_scope(
        self,
        access: Access,
        tenant: int,
        library: int | None,
        query: str,
        limit: int = 20,
        offset: int = 0,
        source_format: str | None = None,
        directory: int | None = None,
        status: str | None = None,
        return_state: bool = False,
    ) -> list[Hit] | SearchScopePage:
        """Search active generations and recheck each source grant."""
        if type(limit) is not int or not 1 <= limit <= 20:
            raise ValueError("search limit exceeded")
        if type(offset) is not int or offset < 0:
            raise ValueError("invalid search offset")
        if source_format is not None and source_format not in ("pdf", "text", "markdown"):
            raise ValueError("unsupported search format")
        if status not in (None, "active"):
            raise ValueError("unsupported search status")
        if directory is not None and (type(directory) is not int or directory <= 0):
            raise ValueError("invalid search directory")
        if access.user.tenant_id != tenant or (
            library is not None and (type(library) is not int or library <= 0)
        ):
            raise PermissionError("unavailable library scope")
        if directory is not None and library is None:
            raise ValueError("directory filter requires library scope")
        # Authorize the library before consulting the index.  A query that has
        # no candidates must not turn a missing library membership into a
        # successful empty response.  The placeholder document is used only
        # for the existing library-scope contract and never reaches Meta or a
        # source reader.
        if library is not None:
            await access.require_library(Document(tenant, library, 1, 1), "read")
        # Keep candidate discovery metadata-only.  The index already returns
        # generation identities, so loading every active generation in a large
        # library is unnecessary.  Candidate generations are fetched in small
        # batches as pages arrive, then source and membership checks happen
        # before indexed parts are loaded.
        active: dict[str, tuple[Document, str | None, UUID, str]] = {}
        looked_up: set[UUID] = set()
        hits = []
        loaded: dict[UUID, tuple[Document, str | None, object, str]] = {}
        denied: set[UUID] = set()
        source_denied = False
        stale_index = False
        seen: set[str] = set()
        page_size = limit
        exhausted = False
        while len(hits) < page_size:
            ids = await (
                self.index.search_tenant(tenant, query, page_size, offset)
                if library is None
                else self.index.search_library(tenant, library, query, page_size, offset)
            )
            if not ids:
                exhausted = True
                break
            offset += len(ids)
            candidate_generations: list[UUID] = []
            for candidate in ids:
                if candidate in seen:
                    continue
                seen.add(candidate)
                generation_hex, separator, part_text = candidate.rpartition("_")
                if not separator or not part_text.isdigit():
                    continue
                try:
                    generation = UUID(hex=generation_hex)
                except (ValueError, AttributeError):
                    continue
                if generation not in looked_up:
                    looked_up.add(generation)
                    candidate_generations.append(generation)
            if candidate_generations:
                placeholders = ",".join(["%s"] * len(candidate_generations))
                if library is None:
                    statement = (
                        "SELECT generation,library,engine,item,git_blob,source_format FROM pdf_generation "
                        "WHERE tenant=%s AND state='active' "
                        f"AND generation IN ({placeholders})"
                    )
                    params = (tenant, *candidate_generations)
                    if source_format is not None:
                        statement += " AND source_format=%s"
                        params += (source_format,)
                    rows = await (
                        await self.db.execute(
                            statement,
                            params,
                        )
                    ).fetchall()
                    active.update(
                        {
                            generation.hex: (
                                Document(tenant, current_library, engine, item),
                                git_blob,
                                generation,
                                source_format,
                            )
                            for generation, current_library, engine, item, git_blob, source_format in rows
                        }
                    )
                else:
                    statement = (
                        "SELECT generation,engine,item,git_blob,source_format FROM pdf_generation "
                        "WHERE tenant=%s AND library=%s AND state='active' "
                        f"AND generation IN ({placeholders})"
                    )
                    params = (tenant, library, *candidate_generations)
                    if source_format is not None:
                        statement += " AND source_format=%s"
                        params += (source_format,)
                    if directory is not None:
                        statement += (
                            " AND EXISTS (SELECT 1 FROM library_document_directory b "
                            "WHERE b.tenant=pdf_generation.tenant "
                            "AND b.library=pdf_generation.library "
                            "AND b.engine=pdf_generation.engine "
                            "AND b.item=pdf_generation.item "
                            "AND b.directory=%s)"
                        )
                        params += (directory,)
                    rows = await (
                        await self.db.execute(
                            statement,
                            params,
                        )
                    ).fetchall()
                    active.update(
                        {
                            generation.hex: (
                                Document(tenant, library, engine, item),
                                git_blob,
                                generation,
                                source_format,
                            )
                            for generation, engine, item, git_blob, source_format in rows
                        }
                    )
            for candidate in ids:
                generation_hex, separator, part_text = candidate.rpartition("_")
                if not separator or not part_text.isdigit() or generation_hex not in active:
                    continue
                doc, git_blob, generation, source_format = active[generation_hex]
                if generation in denied:
                    continue
                if generation not in loaded:
                    try:
                        await self._verify_search_source(access, doc, generation, source_format, git_blob)
                    except SourceVersionChanged:
                        stale_index = True
                        denied.add(generation)
                        continue
                    except PermissionError as exc:
                        if getattr(exc, "error_code", "") == "source_authorization_required":
                            source_denied = True
                        denied.add(generation)
                        continue
                    except ValueError:
                        denied.add(generation)
                        continue
                    row = await (
                        await self.db.execute(
                            f"SELECT parts FROM pdf_generation WHERE {MATCH} AND generation=%s AND state='active'",
                            (*doc.key, generation),
                        )
                    ).fetchone()
                    if not row:
                        denied.add(generation)
                        continue
                    try:
                        parts = self._validate_parts(row[0])
                    except ValueError:
                        denied.add(generation)
                        continue
                    loaded[generation] = (doc, git_blob, parts, source_format)
                _, _, parts, source_format = loaded[generation]
                part = int(part_text)
                if part < 0 or part >= len(parts):
                    continue
                loc = parts[part]["location"]
                hits.append(
                    Hit(
                        Citation(doc, generation, part),
                        parts[part]["text"],
                        loc.get("page"),
                        tuple(loc["bbox"]) if loc.get("bbox") is not None else None,
                        loc,
                    )
                )
                if len(hits) >= page_size:
                    break
            if len(ids) < page_size:
                exhausted = True
                break

        # Recheck every generation immediately before delivery. Meta remains the
        # source of current catalog visibility, while source bytes are not read
        # again for every candidate.
        valid = set()
        for generation, (doc, git_blob, _, source_format) in loaded.items():
            try:
                await self._verify_search_source(access, doc, generation, source_format, git_blob)
                # A library search may span several requests to Meilisearch.
                # Recheck the generation state immediately before delivery so
                # an unlink or replacement that retires a generation after its
                # parts were loaded cannot leak the old passage in this response.
                if not await (
                    await self.db.execute(
                        f"SELECT 1 FROM pdf_generation WHERE {MATCH} AND generation=%s AND state=%s",
                        (*doc.key, generation, "active"),
                    )
                ).fetchone():
                    raise PermissionError("inactive generation")
            except SourceVersionChanged:
                stale_index = True
                continue
            except PermissionError as exc:
                if getattr(exc, "error_code", "") == "source_authorization_required":
                    source_denied = True
                continue
            except ValueError:
                continue
            valid.add(generation)
        result = [hit for hit in hits if hit.citation.generation in valid]
        if not result and source_denied:
            # Give the caller the stable request-entry error when every
            # candidate is blocked by source permission. Mixed libraries still
            # return permitted hits while hiding denied candidates.
            from source import SourceAuthorizationRequired

            raise SourceAuthorizationRequired
        if return_state:
            return SearchScopePage(result, offset, exhausted, stale_index)
        return result

    async def search_revision(
        self,
        tenant: int,
        library: int | None,
        source_format: str | None = None,
        directory: int | None = None,
    ) -> str:
        """Return the active generation revision used to bind a search cursor."""

        if type(tenant) is not int or tenant <= 0:
            raise ValueError("invalid search tenant")
        if library is not None and (type(library) is not int or library <= 0):
            raise ValueError("invalid search library")
        if source_format is not None and source_format not in ("pdf", "text", "markdown"):
            raise ValueError("unsupported search format")
        if directory is not None and (library is None or type(directory) is not int or directory <= 0):
            raise ValueError("invalid search directory")
        statement = (
            "SELECT generation,digest,source_format FROM pdf_generation "
            "WHERE tenant=%s AND state='active'"
        )
        params: tuple = (tenant,)
        if library is not None:
            statement += " AND library=%s"
            params += (library,)
        if source_format is not None:
            statement += " AND source_format=%s"
            params += (source_format,)
        if directory is not None:
            statement += (
                " AND EXISTS (SELECT 1 FROM library_document_directory b "
                "WHERE b.tenant=pdf_generation.tenant "
                "AND b.library=pdf_generation.library "
                "AND b.engine=pdf_generation.engine "
                "AND b.item=pdf_generation.item "
                "AND b.directory=%s)"
            )
            params += (directory,)
        statement += " ORDER BY generation"
        rows = await (await self.db.execute(statement, params)).fetchall()
        return build_search_revision(
            ((str(generation), digest, source_format) for generation, digest, source_format in rows),
            sort="relevance,id",
        )

    async def search_library_page(
        self,
        access: Access,
        tenant: int,
        library: int,
        query: str,
        limit: int = 20,
        offset: int = 0,
        source_format: str | None = None,
        directory: int | None = None,
        status: str | None = None,
    ) -> SearchScopePage:
        result = await self._search_scope(
            access, tenant, library, query, limit, offset, source_format, directory, status,
            return_state=True,
        )
        assert isinstance(result, SearchScopePage)
        return result

    async def search_tenant_page(
        self,
        access: Access,
        tenant: int,
        query: str,
        limit: int = 20,
        offset: int = 0,
        source_format: str | None = None,
        status: str | None = None,
    ) -> SearchScopePage:
        result = await self._search_scope(
            access, tenant, None, query, limit, offset, source_format, None, status,
            return_state=True,
        )
        assert isinstance(result, SearchScopePage)
        return result

    async def search_library(
        self,
        access: Access,
        tenant: int,
        library: int,
        query: str,
        limit: int = 20,
        offset: int = 0,
        source_format: str | None = None,
        directory: int | None = None,
        status: str | None = None,
    ) -> list[Hit]:
        return await self._search_scope(
            access, tenant, library, query, limit, offset, source_format, directory, status
        )

    async def search_tenant(
        self,
        access: Access,
        tenant: int,
        query: str,
        limit: int = 20,
        offset: int = 0,
        source_format: str | None = None,
        directory: int | None = None,
        status: str | None = None,
    ) -> list[Hit]:
        return await self._search_scope(
            access, tenant, None, query, limit, offset, source_format, directory, status
        )

    async def _citation_generation(self, access, citation, formats):
        doc = citation.document
        require_user(access, doc)
        await access.require_library(doc, "read")
        row = await self._active(doc)
        if not row or row.source_format not in formats:
            raise PermissionError("inactive citation")
        if row.generation != citation.generation:
            # Do not disclose a replacement to someone who lost source access.
            await access.check_source_read(doc, row.source_format)
            await self._require_protection(access, doc, row.generation)
            raise SourceVersionChanged
        return row

    async def open(self, access: Access, citation: Citation):
        doc = citation.document
        row = await self._citation_generation(access, citation, ("pdf",))
        # One authorized source snapshot serves the citation lookup, parser and
        # protection projection.  The digest binds it to the active generation.
        data = await access.read(doc)
        if sha256(data).hexdigest() != row.digest:
            raise SourceVersionChanged
        parts = await self._parts(access, doc, row, source_verified=True)
        if type(citation.part) is not int or not 0 <= citation.part < len(parts):
            raise PermissionError("unknown part")
        if getattr(access, "protection", None) is not None and access.protection.enabled:
            async def read_authorized_source():
                # The source bytes were authorized and digest-checked above.
                # Reader may ask for the same payload more than once while
                # parsing, but every request must reuse that one snapshot.
                return data

            raw_parts = await self.parser(
                lambda: self._require_active_generation(
                    access, doc, row.generation, row.source_format, verify_protection=False
                ),
                read_authorized_source,
                row.digest,
            )
            protected = await access.protect_parts(
                doc, raw_parts, "read", PARSER_VERSION, NORMALIZATION_PROFILE
            )
            # A citation identifies one parsed part.  Returning every protected
            # part here would expose unrelated passages while keeping a
            # location that points only at the requested part.  Revalidate the
            # protected shape and use the matching protected location so a
            # protection transform cannot silently change citation semantics.
            protected = self._validate_parts(protected)
            if citation.part >= len(protected):
                raise PermissionError("unknown protected part")
            await self._require_active_generation(
                access, doc, row.generation, row.source_format
            )
            protected_part = protected[citation.part]
            return protected_part["text"].encode("utf-8"), {
                **protected_part["location"],
                "type": "protected-text",
            }
        await self._require_active_generation(
            access, doc, row.generation, row.source_format
        )
        return data, parts[citation.part]["location"]

    async def open_text(self, access: Access, citation: Citation):
        doc = citation.document
        row = await self._citation_generation(access, citation, ("text", "markdown"))
        parts = await self._parts(access, doc, row)
        if type(citation.part) is not int or not 0 <= citation.part < len(parts):
            raise PermissionError("unknown part")
        if getattr(getattr(access, "protection", None), "enabled", False):
            # Indexed text is protected with the index action.  Rebuild the
            # canonical text from the current source and apply the read action
            # before returning a citation.  Returning stored parts here would
            # bypass a stricter read projection or deliver stale protected
            # text after a source/projection revision.
            data = await access.read_for(doc, "read", (row.source_format,))
            if sha256(data).hexdigest() != row.digest:
                raise SourceVersionChanged
            raw_parts = parse_document_text(
                data,
                row.digest,
                FormatFacts(row.source_format, "document", "single"),
            )
            protected = await access.protect_parts(
                doc,
                raw_parts,
                "read",
                TEXT_PARSER_VERSION,
                NORMALIZATION_PROFILE,
            )
            await self._require(access, doc, row.generation, row.digest, "active", row.source_format)
            await self._require_protection(access, doc, row.generation)
            if citation.part >= len(protected):
                raise PermissionError("unknown part")
            return protected[citation.part]["text"], protected[citation.part]["location"]
        location = parts[citation.part]["location"]
        return parts[citation.part]["text"], location

    async def unlink(self, access: Access, doc: Document, generation: UUID):
        require_user(access, doc)
        await access.require_unlink(doc)
        await self.db.execute(
            f"UPDATE pdf_generation SET state='retired',parts=NULL WHERE {MATCH} AND generation=%s",
            (*doc.key, generation),
        )
        await recover_writes(self.db, self.index, doc)

    async def collect(self, doc: Document, *, only_generation: UUID | None = None):
        query = (
            "SELECT generation FROM pdf_generation "
            f"WHERE {MATCH} AND state IN ('failed','retired') AND NOT writer_open "
            "AND failure_code IS DISTINCT FROM 'index_write_reconciled'"
        )
        params = doc.key
        if only_generation is not None:
            query += " AND generation=%s"
            params = (*params, only_generation)
        retired = await (await self.db.execute(query, params)).fetchall()
        for (generation,) in retired:
            await self.index.remove(generation)
            # Keep failed generations as an auditable retry record. Retired
            # generations are removed after their external index is cleared.
            await self.db.execute(
                "DELETE FROM pdf_generation WHERE generation=%s AND state='retired'", (generation,)
            )
