# The task holds all information; files go to object storage

Status: Accepted

The earlier workflow tool wrote its progress to an external tracker (GitHub issues, Linear). cotask is the place where people and agents work, so the task and its room hold all information. The engine does not update an external tracker, and the plan to add trackers is dropped.

A task and its room accept files: images, video and other common types. The server stores them behind a storage interface with two implementations: the local disk and S3 (or an S3-compatible service). A file has a limit of 100 MB. The browser and the CLI upload through the server. A download is a redirect to a presigned URL that is valid for 30 minutes, or a stream from the local disk. Agents attach files with `cotask attach`.

Development uses the local disk, or an existing bucket with the prefix `cotask/`. Production uses its own bucket.

We rejected direct uploads from the browser to S3 for now, because they need a CORS configuration on the bucket and the product has few users.
