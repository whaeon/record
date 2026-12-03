"""Application-level provider wiring.

Adapters are registered here as they are implemented (T-46+). The registry
itself is source-agnostic; adding a source means calling ``registry.register``.
"""

from __future__ import annotations

from .config import load_settings
from .provider import ProviderRegistry
from .provider.akshare_provider import AkshareProvider
from .provider.csv_freefloat import CsvFreeFloatProvider
from .provider.eastmoney_freefloat import EastmoneyFreeFloatProvider

registry = ProviderRegistry()
registry.register(AkshareProvider())
registry.register(EastmoneyFreeFloatProvider())
registry.register(CsvFreeFloatProvider(load_settings().free_float_csv_dir))
