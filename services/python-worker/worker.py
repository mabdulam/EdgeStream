#!/usr/bin/env python3
"""
Background worker for processing media metadata asynchronously.
Uses Celery for task queue management with Redis as broker.
"""

import os
import time
import structlog
from celery import Celery
from dotenv import load_dotenv
import psycopg2
import redis
import json

# Load environment variables
load_dotenv()

# Configure structured logging
structlog.configure(
    processors=[
        structlog.processors.TimeStamper(fmt="iso"),
        structlog.processors.add_log_level,
        structlog.processors.JSONRenderer()
    ]
)

logger = structlog.get_logger()

# Initialize Celery
redis_host = os.getenv('REDIS_HOST', 'localhost')
redis_port = os.getenv('REDIS_PORT', '6379')
redis_url = f'redis://{redis_host}:{redis_port}/0'

app = Celery('edgestream_worker', broker=redis_url, backend=redis_url)

app.conf.update(
    task_serializer='json',
    accept_content=['json'],
    result_serializer='json',
    timezone='UTC',
    enable_utc=True,
    worker_prefetch_multiplier=4,
    worker_max_tasks_per_child=1000,
)

# Database connection
def get_db_connection():
    """Create and return a database connection."""
    return psycopg2.connect(
        host=os.getenv('DB_HOST', 'localhost'),
        port=os.getenv('DB_PORT', '5432'),
        database=os.getenv('DB_NAME', 'edgestream'),
        user=os.getenv('DB_USER', 'postgres'),
        password=os.getenv('DB_PASSWORD', 'postgres')
    )

# Redis connection
def get_redis_client():
    """Create and return a Redis client."""
    return redis.Redis(
        host=redis_host,
        port=int(redis_port),
        decode_responses=True
    )

@app.task(bind=True, max_retries=3, default_retry_delay=5)
def process_metadata(self, metadata_id):
    """
    Process metadata asynchronously.
    This can include tasks like:
    - Generating thumbnails
    - Extracting additional metadata
    - Running analytics
    - Triggering notifications
    """
    try:
        logger.info("Processing metadata", metadata_id=metadata_id)

        # Get metadata from database
        conn = get_db_connection()
        cursor = conn.cursor()

        cursor.execute(
            "SELECT id, media_id, title, format, tags FROM metadata WHERE id = %s",
            (metadata_id,)
        )
        result = cursor.fetchone()

        if not result:
            logger.error("Metadata not found", metadata_id=metadata_id)
            return {"status": "error", "message": "Metadata not found"}

        metadata_id, media_id, title, format_type, tags = result

        # Simulate processing (replace with actual processing logic)
        time.sleep(0.1)

        # Example: Update processing status
        cursor.execute(
            "UPDATE metadata SET updated_at = NOW() WHERE id = %s",
            (metadata_id,)
        )
        conn.commit()

        # Cache processing result
        redis_client = get_redis_client()
        cache_key = f"processed:{metadata_id}"
        redis_client.setex(
            cache_key,
            3600,  # 1 hour TTL
            json.dumps({
                "metadata_id": metadata_id,
                "media_id": media_id,
                "processed_at": time.time(),
                "status": "completed"
            })
        )

        cursor.close()
        conn.close()

        logger.info("Metadata processed successfully", metadata_id=metadata_id)
        return {"status": "success", "metadata_id": metadata_id}

    except Exception as e:
        logger.error("Error processing metadata", metadata_id=metadata_id, error=str(e))
        # Retry with exponential backoff
        raise self.retry(exc=e)

@app.task
def process_batch(metadata_ids):
    """
    Process multiple metadata entries in a batch.
    """
    logger.info("Processing batch", count=len(metadata_ids))

    results = []
    for metadata_id in metadata_ids:
        result = process_metadata.delay(metadata_id)
        results.append(result.id)

    return {"batch_size": len(metadata_ids), "task_ids": results}

@app.task
def cleanup_old_cache():
    """
    Periodic task to clean up old cache entries.
    """
    logger.info("Running cache cleanup")

    redis_client = get_redis_client()
    # Implement cleanup logic here
    # Example: Remove entries older than 24 hours

    return {"status": "completed"}

@app.task
def generate_analytics():
    """
    Periodic task to generate analytics from metadata.
    """
    logger.info("Generating analytics")

    conn = get_db_connection()
    cursor = conn.cursor()

    # Example: Count metadata by format
    cursor.execute("""
        SELECT format, COUNT(*) as count
        FROM metadata
        GROUP BY format
    """)

    analytics = cursor.fetchall()

    # Store analytics in Redis
    redis_client = get_redis_client()
    redis_client.setex(
        "analytics:format_distribution",
        3600,
        json.dumps({format_type: count for format_type, count in analytics})
    )

    cursor.close()
    conn.close()

    logger.info("Analytics generated", record_count=len(analytics))
    return {"status": "completed", "records": len(analytics)}

# Periodic tasks configuration
app.conf.beat_schedule = {
    'cleanup-cache-every-hour': {
        'task': 'worker.cleanup_old_cache',
        'schedule': 3600.0,  # Every hour
    },
    'generate-analytics-every-5min': {
        'task': 'worker.generate_analytics',
        'schedule': 300.0,  # Every 5 minutes
    },
}

if __name__ == '__main__':
    logger.info("Starting EdgeStream worker")
    app.start()
