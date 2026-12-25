"""在新目录中从原始 safetensors 导出固定尺寸树冠模型，无需业务影像。"""

from pathlib import Path
import torch
from safetensors.torch import load_file
from torchvision.models.detection.backbone_utils import resnet_fpn_backbone
from torchvision.models.detection.retinanet import RetinaNet
from torchvision.ops.feature_pyramid_network import LastLevelP6P7
from torchvision.ops.misc import FrozenBatchNorm2d


class Detector(torch.nn.Module):
    def __init__(self, model):
        super().__init__()
        self.model = model

    def forward(self, x):
        result = self.model([x[0]])[0]
        lo, hi = result["boxes"][:, :2], result["boxes"][:, 2:]
        score = result["scores"][:, None]
        rows = torch.cat(((hi + lo) * 0.5, hi - lo, score, score * 0), 1)
        return torch.cat([rows, rows.new_zeros((300, 6))], 0)[:300].T.reshape(1, 6, 300)


torch.set_num_threads(3)
backbone = resnet_fpn_backbone(
    backbone_name="resnet50",
    weights=None,
    norm_layer=FrozenBatchNorm2d,
    trainable_layers=3,
    returned_layers=[2, 3, 4],
    extra_blocks=LastLevelP6P7(256, 256),
)
m = RetinaNet(backbone, num_classes=1, score_thresh=0.25, nms_thresh=0.12)
m.load_state_dict(
    {k.removeprefix("model."): v for k, v in load_file("model.safetensors").items()},
    strict=True,
)
with torch.inference_mode():
    detector = Detector(m).eval()
    pixels = torch.frombuffer(
        bytearray(Path("smoke.rgb").read_bytes()), dtype=torch.uint8
    )
    x = pixels.reshape(1, 224, 224, 3).permute(0, 3, 1, 2).float() / 255
    import numpy as np

    np.save("reference.npy", detector(x).numpy())
    torch.onnx.export(
        detector,
        (x,),
        "model.onnx",
        opset_version=17,
        dynamo=False,
        input_names=["rgb"],
        output_names=["crowns"],
        external_data=False,
    )
