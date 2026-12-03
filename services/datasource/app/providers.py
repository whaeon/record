"""Application-level provider wiring.

Adapters are registered here as they are implemented (T-46+). The registry
itself is source-agnostic; adding a source means calling ``registry.register``.
"""

from __future__ import annotations

from .provider import ProviderRegistry
from .provider.akshare_provider import AkshareProvider

registry = ProviderRegistry()
registry.register(AkshareProvider())
