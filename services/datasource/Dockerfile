FROM python:3.14-slim

WORKDIR /app

COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt

COPY app ./app

EXPOSE 8090

HEALTHCHECK --interval=10s --timeout=3s --retries=5 CMD ["sh", "-c", "python -c \"import urllib.request,sys; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:8090/healthz').status==200 else 1)\""]

CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8090"]
