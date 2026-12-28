# The VPN engine

[amneziawg-go](https://github.com/amnezia-vpn/amneziawg-go) v3.1.20261221 (MIT, see LICENSE), a fork of
[wireguard-go](https://git.zx2c4.com/wireguard-go) that speaks plain WireGuard as well. Left out: tests, the
command and the files for systems other than Linux.

One line differs: `PreallocatedBuffersPerPool` in `device/queueconstants_default.go` is 1024 where upstream has no
limit. Under a fast download the queues could otherwise take more memory than the TV has.
