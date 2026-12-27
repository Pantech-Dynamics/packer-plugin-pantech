# Pantech Image Data Source

Type: `pantech-image`

The `pantech-image` data source looks up one image: a catalogue image by `slug`, one of your custom images by
`name`, or any image by `id`. Only images that can launch servers are returned (custom images that are still being
made, failed or deleted are skipped). Use it to start a build from an earlier one.

## Configuration Reference

### Required

<!-- Code generated from the comments of the AccessConfig struct in common/access_config.go; DO NOT EDIT MANUALLY -->

- `api_key` (string) - A Pantech API key (`PAN_...`). Defaults to the `PANTECH_API_KEY`
  environment variable, which keeps the key out of templates. Treat it as
  sensitive: declare the variable that holds it with `sensitive = true`.
  The key is never written to logs. Building an image needs a key with
  the **Read and write** scope; the data source needs only **Read only**.

<!-- End of code generated from the comments of the AccessConfig struct in common/access_config.go; -->


### Optional

<!-- Code generated from the comments of the AccessConfig struct in common/access_config.go; DO NOT EDIT MANUALLY -->

- `api_url` (string) - The public API's base URL. Defaults to the `PANTECH_API_URL`
  environment variable, then to `https://api.pantechdynamics.com/public/v1`.
  It must use `https`; `http` is accepted only for `localhost`.

<!-- End of code generated from the comments of the AccessConfig struct in common/access_config.go; -->


<!-- Code generated from the comments of the Config struct in datasource/image/data.go; DO NOT EDIT MANUALLY -->

- `id` (string) - The image's id (`img_...` or `cimg_...`).

- `name` (string) - The image's exact name, such as the `image_name` of an earlier build.

- `slug` (string) - A catalogue image's slug, such as `ubuntu-24-04`.

- `visibility` (string) - Which images to search: `private` (your custom images), `public` (the
  catalogue) or `all`. Defaults to `all`.

- `zone` (string) - Only images that can launch servers in this zone, such as `af-abj-1`.

- `most_recent` (bool) - When several images match `name`, use the newest instead of failing.

<!-- End of code generated from the comments of the Config struct in datasource/image/data.go; -->


## Output

<!-- Code generated from the comments of the DatasourceOutput struct in datasource/image/data.go; DO NOT EDIT MANUALLY -->

- `id` (string) - The image's id. Pass it to the builder's `image_id`, or to an
  instance's `image_id` to launch servers from it.

- `name` (string) - The image's name.

- `slug` (string) - The catalogue slug (empty for custom images).

- `visibility` (string) - `public` (catalogue) or `private` (your custom image).

- `os_family` (string) - `linux` or `windows`.

- `zones` ([]string) - The zones the image can launch servers in.

- `status` (string) - For custom images, `available`; empty for catalogue images.

- `min_disk_gb` (int64) - The smallest plan disk, in GB, that holds the image (custom images).

- `size_bytes` (int64) - The stored size in bytes (custom images).

- `source_image_id` (string) - The catalogue image a custom image was made from.

- `created_at` (string) - When the image was made (RFC 3339), for custom images.

<!-- End of code generated from the comments of the DatasourceOutput struct in datasource/image/data.go; -->


## Example

```hcl
data "pantech-image" "base" {
  name        = "web-base"
  visibility  = "private"
  most_recent = true
}

source "pantech" "app" {
  plan_slug    = "starter"
  image_id     = data.pantech-image.base.id
  ssh_username = "ubuntu"
  image_name   = "app-${formatdate("YYYYMMDD-hhmm", timestamp())}"
}
```
