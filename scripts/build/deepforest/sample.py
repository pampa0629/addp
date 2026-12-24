"""Generate a deterministic synthetic crown patch without business imagery."""

import numpy as np
from scipy.ndimage import gaussian_filter

rng = np.random.default_rng(15)
y, x = np.mgrid[:224, :224]
a = np.full((224, 224, 3), [120.0, 115.0, 100.0]) + rng.normal(0, 4, (224, 224, 1))
for _ in range(7):
    cx, cy = rng.integers(26, 198, 2)
    r = 14
    shadow = (x - cx - 8) ** 2 + (y - cy - 6) ** 2 < r * r
    a[shadow] *= 0.52
    dist = ((x - cx) ** 2 + (y - cy) ** 2) / r**2
    z = 1 - dist + 0.24 * gaussian_filter(rng.normal(0, 1, dist.shape), 0.8)
    g = np.clip(
        (
            0.45
            + 0.6 * z
            - 0.38 * (x - cx) / r
            + 0.44 * gaussian_filter(rng.normal(0, 1, dist.shape), 0.7)
        ),
        0.2,
        1.5,
    )
    a[z > 0] = (np.array([69, 101, 43])[None, None, :] * g[:, :, None])[z > 0]
a = gaussian_filter(a, (0.7, 0.7, 0)).clip(0, 255).astype("uint8")
a.tofile("smoke.rgb")
