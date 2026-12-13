FROM python:3.14-slim AS build

WORKDIR /app

RUN apt-get update \
	&& apt-get install -y --no-install-recommends build-essential \
	&& rm -rf /var/lib/apt/lists/*

COPY requirements.txt ./
RUN pip install --no-cache-dir --prefix=/install -r requirements.txt

FROM python:3.14-slim

ENV PYTHONUNBUFFERED=1 \
	TZ=Asia/Shanghai

RUN apt-get update \
	&& apt-get install -y --no-install-recommends tzdata \
	&& rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY --from=build /install /usr/local
COPY app ./app
# Unit tests ship with the image so `python -m unittest discover -s tests -t .`
# works in the deployed container without extra tooling.
COPY tests ./tests

EXPOSE 8090

HEALTHCHECK --interval=10s --timeout=3s --retries=5 CMD ["sh", "-c", "python -c \"import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8090/healthz').status==200 else 1)\""]

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8090"]
