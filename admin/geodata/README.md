# IP 归属地离线数据

使用上游 https://github.com/lionsoul2014/ip2region 的 IPv4 XDB 数据。

复用来源：相邻 `kiro2cc-proxy/assets/ip2region_v4.xdb`，原样复制。
文件大小：11,114,380 字节。
SHA-256：`6307a9696f5711f84bcb8b25f07894de68a64a0ed4a1cc7e990562dd3084f210`。

解析字段为 `国家|省份|城市|ISP|ISO`，使用日志仅展示国家与城市。
数据固定内嵌，不自动更新，不支持 IPv6，不向外部服务发送 IP。

保留上游许可于 `ip2region.LICENSE`；分发独立二进制时应同时携带许可文件。
