# For full specification on the configuration of this file visit:
# https://github.com/hashicorp/integration-template#metadata-configuration
integration {
  name        = "Pantech"
  description = "Build Pantech custom images from a temporary server, and look up images by id, name or slug."
  identifier  = "packer/Pantech-Dynamics/pantech"
  component {
    type = "builder"
    name = "Pantech"
    slug = "pantech"
  }
  component {
    type = "data-source"
    name = "Pantech Image"
    slug = "image"
  }
}
