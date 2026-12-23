"""Shared, ordered window ranges for detection and segmentation."""
from dataclasses import asdict, dataclass
import hashlib
import json


@dataclass(frozen=True)
class Partition:
    index: int
    count: int

    def validate(self):
        if (type(self.index) is not int or type(self.count) is not int
                or not 2 <= self.count <= 64 or not 1 <= self.index <= self.count):
            raise ValueError("invalid inference partition")

    def bounds(self, total):
        self.validate()
        if self.count > total:
            raise ValueError("more partitions than windows")
        return total * (self.index - 1) // self.count, total * self.index // self.count

    def identity(self, source, tenant_id, model, scale, window_m, threshold, multi_view, algorithm):
        if type(tenant_id) is not int or tenant_id < 1:
            raise ValueError("invalid partition tenant")
        with open(source.GetDescription(), "rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        key = [algorithm, tenant_id, digest, asdict(model), scale, window_m, threshold, multi_view, self.count]
        return hashlib.sha256(json.dumps(key, separators=(",", ":"), allow_nan=False).encode()).hexdigest()

    def summary(self, total):
        return dict(partition_index=self.index, partition_count=self.count,
                    total_windows=total, complete=self.index == self.count)
