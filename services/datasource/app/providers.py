"""Application-level provider wiring.

Adapters are registered here as they are implemented (T-46+). The registry
itself is source-agnostic; adding a source means calling ``registry.register``.
"""

from __future__ import annotations

from .catalog import SOURCE_LABELS
from .config import load_settings
from .provider import ProviderRegistry
from .provider.akshare_provider import AkshareProvider
from .provider.csv_freefloat import CsvFreeFloatProvider
from .provider.eastmoney_freefloat import EastmoneyFreeFloatProvider
from .provider.sina_batch import SinaBatchProvider
from .provider.tencent_batch import TencentBatchProvider
from .provider.sina_minute import SinaMinuteProvider
from .provider.ths_limit import ThsLimitProvider
from .provider.tencent_minute import TencentMinuteProvider
from .provider.index_market import IndexMarketProvider

registry = ProviderRegistry()
registry.register(TencentBatchProvider())
registry.register(SinaBatchProvider())
registry.register(TencentMinuteProvider())
registry.register(IndexMarketProvider())
registry.register(SinaMinuteProvider())
registry.register(ThsLimitProvider())
# akshare stays registered (and last) for daily_bars via routing priority.
registry.register(AkshareProvider())
registry.register(EastmoneyFreeFloatProvider())
registry.register(CsvFreeFloatProvider(load_settings().free_float_csv_dir))

# Every registered provider needs a diagnostic display label in the single
# datasource metadata declaration; fail fast when a new adapter forgets it.
assert set(registry.names()) == set(SOURCE_LABELS), (
    "provider display labels out of sync with registered sources"
)
