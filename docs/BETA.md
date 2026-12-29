BlackBox records Linux server activity so you can rewind to a slowdown, compare processes and resource usage, and review the evidence behind an incident. Fleet lets you investigate multiple servers from one dashboard while each member keeps its own history.

### Run the beta on Linux

Download **blackbox-linux-amd64.tar.gz** for Intel or AMD servers, or **blackbox-linux-arm64.tar.gz** for 64-bit ARM. Download **SHA256SUMS** into the same directory. Each archive includes the dashboard and a separate recorder for remote hosts.

```bash
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf blackbox-linux-amd64.tar.gz
./linux-amd64/blackbox serve -data-dir ./blackbox-data
```

On ARM64, replace both occurrences of `amd64` with `arm64`. Check that the archive reports `OK` before extracting it. Open http://127.0.0.1:7070 on the server and enter the one-time setup token from the terminal.

### What to try

- Open Time Machine after collecting a few minutes of data. Select a CPU spike and compare it with nearby process snapshots.
- Connect another installation under Settings → Fleet. See the [Fleet guide](https://github.com/bb82dabn/blackbox/blob/main/docs/FLEET.md).
- For Docker Compose, follow the [installation guide](https://github.com/bb82dabn/blackbox/blob/main/docs/INSTALL.md). The default container has limited host process and filesystem visibility.

This is a **public beta**. Keep backups, monitor free disk space and test with noncritical workloads first. [Report bugs](https://github.com/bb82dabn/blackbox/issues) with your architecture, installation method and steps to reproduce. Remove tokens and private logs first.
