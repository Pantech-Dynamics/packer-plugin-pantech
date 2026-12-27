packer {
  required_plugins {
    pantech = {
      version = ">= 0.1.0"
      source  = "github.com/Pantech-Dynamics/pantech"
    }
  }
}

# The API key is read from PANTECH_API_KEY, so it never appears in this file.

variable "my_ip" {
  type        = string
  description = "The public IPv4 address Packer connects from (SSH is allowed from it only)."
}

variable "region" {
  type    = string
  default = "af-abj"
}

data "pantech-image" "ubuntu" {
  slug       = "ubuntu-24-04"
  visibility = "public"
}

locals {
  stamp = formatdate("YYYYMMDD-hhmm", timestamp())
}

source "pantech" "web" {
  plan_slug    = "starter"
  image_id     = data.pantech-image.ubuntu.id
  region       = var.region
  ssh_username = "ubuntu"
  image_name   = "web-${local.stamp}"

  # SSH is allowed from this address only. Without it (or source_ip_lookup_url)
  # the build refuses to start rather than open SSH to the whole internet.
  temporary_security_group_source_cidrs = ["${var.my_ip}/32"]
  ssh_clear_authorized_keys             = true

  instance_tags = {
    purpose = "image-build"
  }

  user_data = <<-EOT
    #cloud-config
    package_update: true
  EOT
}

build {
  sources = ["source.pantech.web"]

  provisioner "shell" {
    inline = [
      "cloud-init status --wait",
      "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y nginx",
      "sudo systemctl enable nginx",
      "echo 'built by packer' | sudo tee /var/www/html/index.html",
    ]
  }

  # Leave nothing machine-specific in the image.
  provisioner "shell" {
    inline = [
      "sudo cloud-init clean --logs --seed",
      "sudo rm -f /etc/ssh/ssh_host_*",
      "sudo truncate -s 0 /etc/machine-id",
      "rm -f ~/.bash_history",
    ]
  }

  post-processor "manifest" {
    output     = "manifest.json"
    strip_path = true
  }
}
