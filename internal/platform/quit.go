package platform

import "encoding/binary"

// listenersOn 从 Windows 的 TCP 监听表（GetExtendedTcpTable 的结果）里找出在 port 端口上监听的进程。
// 表的开头是行数，后面一行一个：IPv4 每行 24 字节，IPv6 每行 56 字节，端口是网络字节序。
// 只是解析一段内存，不放在 _windows 文件里，在 Mac 上也能测。
func listenersOn(table []byte, v6 bool, port int) (pids []uint32) {
	size, portAt, pidAt := 24, 8, 20
	if v6 {
		size, portAt, pidAt = 56, 20, 52
	}
	if len(table) < 4 {
		return nil
	}
	rows := table[4:]
	for n := binary.LittleEndian.Uint32(table); n > 0 && len(rows) >= size; n-- {
		if int(binary.BigEndian.Uint16(rows[portAt:])) == port {
			pids = append(pids, binary.LittleEndian.Uint32(rows[pidAt:]))
		}
		rows = rows[size:]
	}
	return pids
}
