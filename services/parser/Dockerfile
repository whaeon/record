FROM python:3.14-slim AS build

# Build-time network knobs (same convention as datasource):
#   docker compose build --build-arg PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple
ARG PIP_INDEX_URL=https://pypi.org/simple
ARG APT_MIRROR=
ARG HTTP_PROXY
ARG HTTPS_PROXY
ENV PIP_INDEX_URL=${PIP_INDEX_URL} \
	PIP_DEFAULT_TIMEOUT=60 \
	HTTP_PROXY=${HTTP_PROXY} \
	HTTPS_PROXY=${HTTPS_PROXY} \
	http_proxy=${HTTP_PROXY} \
	https_proxy=${HTTPS_PROXY}

WORKDIR /app

RUN if [ -n "$APT_MIRROR" ]; then \
		mirror="${APT_MIRROR%/}"; mirror="${mirror%/debian}"; \
		for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.sources; do \
			[ -f "$f" ] && sed -i "s|http://deb.debian.org|$mirror|g" "$f"; \
		done; \
	fi; \
	if [ -n "$HTTP_PROXY" ]; then \
		printf 'Acquire::http::Proxy "%s";\nAcquire::https::Proxy "%s";\n' \
			"$HTTP_PROXY" "$HTTPS_PROXY" > /etc/apt/apt.conf.d/99proxy; \
	fi; \
	apt-get update \
	&& apt-get install -y --no-install-recommends build-essential \
	&& rm -rf /var/lib/apt/lists/*

COPY requirements.txt ./
RUN pip install --no-cache-dir --prefix=/install -r requirements.txt

FROM python:3.14-slim

ARG APT_MIRROR=
ARG HTTP_PROXY
ARG HTTPS_PROXY

ENV PYTHONUNBUFFERED=1 \
	TZ=Asia/Shanghai

RUN if [ -n "$APT_MIRROR" ]; then \
		mirror="${APT_MIRROR%/}"; mirror="${mirror%/debian}"; \
		for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.sources; do \
			[ -f "$f" ] && sed -i "s|http://deb.debian.org|$mirror|g" "$f"; \
		done; \
	fi; \
	if [ -n "$HTTP_PROXY" ]; then \
		printf 'Acquire::http::Proxy "%s";\nAcquire::https::Proxy "%s";\n' \
			"$HTTP_PROXY" "$HTTPS_PROXY" > /etc/apt/apt.conf.d/99proxy; \
	fi; \
	apt-get update \
	&& apt-get install -y --no-install-recommends tzdata \
	&& rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY --from=build /install /usr/local
COPY app ./app
COPY migrate_legacy.py ./
COPY tests ./tests

EXPOSE 8091

HEALTHCHECK --interval=10s --timeout=3s --retries=5 CMD ["sh", "-c", "python -c \"import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8091/healthz').status==200 else 1)\""]

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8091"]
