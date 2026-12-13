data "google_project" "this" {}

resource "google_storage_bucket" "data" {
  name                        = "cs1-${data.google_project.this.project_id}-data"
  location                    = "US-CENTRAL1"
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"

  versioning {
    enabled = true
  }
}

resource "google_pubsub_topic" "dead" {
  name = "cs1-jobs-dead"
}

resource "google_pubsub_topic" "jobs" {
  name = "cs1-jobs"
}

resource "google_pubsub_subscription" "jobs" {
  name  = "cs1-jobs"
  topic = google_pubsub_topic.jobs.id

  dead_letter_policy {
    dead_letter_topic     = google_pubsub_topic.dead.id
    max_delivery_attempts = 5
  }
}

resource "google_pubsub_topic" "events" {
  name = "cs1-events"
}

resource "google_secret_manager_secret" "queue" {
  secret_id = "cs1-app-queue"

  replication {
    user_managed {
      replicas {
        location = "us-central1"
      }
    }
  }
}

resource "google_secret_manager_secret_version" "queue" {
  secret      = google_secret_manager_secret.queue.id
  secret_data = google_pubsub_subscription.jobs.id
}

resource "google_service_account" "worker" {
  account_id   = "cs1-worker"
  display_name = "cs1 worker"
}

resource "google_pubsub_subscription_iam_member" "worker" {
  subscription = google_pubsub_subscription.jobs.name
  role         = "roles/pubsub.subscriber"
  member       = "serviceAccount:${google_service_account.worker.email}"
}

resource "google_storage_bucket_iam_member" "worker" {
  bucket = google_storage_bucket.data.name
  role   = "roles/storage.objectAdmin"
  member = "serviceAccount:${google_service_account.worker.email}"
}
