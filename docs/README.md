The Pantech plugin builds [Pantech](https://pantechdynamics.com) custom images with Packer. Start a temporary
server from a catalogue image (or one of your own images), configure it with any Packer provisioner, and save it as
a private image you can launch servers from with `image_id`.

### Installation

To install this plugin, add it to your Packer configuration and run [`packer init`](https://developer.hashicorp.com/packer/docs/commands/init):

```hcl
packer {
  required_plugins {
    pantech = {
      version = ">= 0.1.0"
      source  = "github.com/Pantech-Dynamics/pantech"
    }
  }
}
```

Alternatively, install it with [`packer plugins install`](https://developer.hashicorp.com/packer/docs/commands/plugins/install):

```sh
$ packer plugins install github.com/Pantech-Dynamics/pantech
```

### Components

#### Builders

- [pantech](/packer/integrations/Pantech-Dynamics/pantech/latest/components/builder/pantech) - Builds a
  Pantech custom image from a temporary server.

#### Data sources

- [pantech-image](/packer/integrations/Pantech-Dynamics/pantech/latest/components/data-source/image) - Looks up an
  image by id, name or slug.

### Authentication

The plugin reads a Pantech API key from `PANTECH_API_KEY` (or the `api_key` setting). Create a key with the
**Read and write** scope for builds; the data source needs only **Read only**. Keep the key out of templates and
version control: pass it in the environment, or declare the variable that holds it with `sensitive = true`.

### Requirements

- Custom images must be enabled for your organization.
- Builds run on Linux images and use SSH. Windows images are not supported.
- A build places a paid order for a temporary server, billed like any other server until the build deletes it.
  Images are billed per GiB-month of stored size.
