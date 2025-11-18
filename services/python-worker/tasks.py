#!/usr/bin/env python3
"""
Task definitions for background processing.
"""

from worker import app, logger, get_db_connection, get_redis_client
import json
import time

@app.task(bind=True, max_retries=3)
def enrich_metadata(self, metadata_id):
    """
    Enrich metadata with additional information.
    This could include external API calls, ML inference, etc.
    """
    try:
        logger.info("Enriching metadata", metadata_id=metadata_id)

        conn = get_db_connection()
        cursor = conn.cursor()

        # Fetch current metadata
        cursor.execute(
            "SELECT media_id, title, description, tags FROM metadata WHERE id = %s",
            (metadata_id,)
        )
        result = cursor.fetchone()

        if not result:
            logger.error("Metadata not found for enrichment", metadata_id=metadata_id)
            return {"status": "error", "message": "Metadata not found"}

        media_id, title, description, tags = result

        # Simulate enrichment (replace with actual logic)
        # Example: Add auto-generated tags, sentiment analysis, etc.
        enriched_tags = json.loads(tags) if tags else {}
        enriched_tags['auto_processed'] = 'true'
        enriched_tags['processing_timestamp'] = str(int(time.time()))

        # Update metadata with enriched data
        cursor.execute(
            "UPDATE metadata SET tags = %s WHERE id = %s",
            (json.dumps(enriched_tags), metadata_id)
        )
        conn.commit()

        # Invalidate cache
        redis_client = get_redis_client()
        cache_key = f"metadata:{metadata_id}"
        redis_client.delete(cache_key)

        cursor.close()
        conn.close()

        logger.info("Metadata enriched successfully", metadata_id=metadata_id)
        return {"status": "success", "metadata_id": metadata_id}

    except Exception as e:
        logger.error("Error enriching metadata", metadata_id=metadata_id, error=str(e))
        raise self.retry(exc=e)

@app.task
def notify_webhook(metadata_id, webhook_url):
    """
    Send webhook notification for processed metadata.
    """
    import requests

    try:
        logger.info("Sending webhook notification", metadata_id=metadata_id, url=webhook_url)

        payload = {
            "metadata_id": metadata_id,
            "event": "metadata_processed",
            "timestamp": time.time()
        }

        response = requests.post(webhook_url, json=payload, timeout=5)
        response.raise_for_status()

        logger.info("Webhook sent successfully", metadata_id=metadata_id, status_code=response.status_code)
        return {"status": "success", "status_code": response.status_code}

    except Exception as e:
        logger.error("Error sending webhook", metadata_id=metadata_id, error=str(e))
        return {"status": "error", "message": str(e)}

@app.task
def archive_old_metadata(days=30):
    """
    Archive metadata older than specified days.
    """
    logger.info("Archiving old metadata", days=days)

    conn = get_db_connection()
    cursor = conn.cursor()

    # Example: Move to archive table or delete
    cursor.execute(f"""
        DELETE FROM metadata
        WHERE created_at < NOW() - INTERVAL '{days} days'
        RETURNING id
    """)

    archived_ids = [row[0] for row in cursor.fetchall()]
    conn.commit()

    cursor.close()
    conn.close()

    logger.info("Metadata archived", count=len(archived_ids))
    return {"status": "completed", "archived_count": len(archived_ids)}
