// eadk-nfsd is the self-contained user-space NFSv3 server helper bundled with
// ssh-bridge-v5. It serves an export over TCP/UDP and answers MOUNTv3 +
// portmapper v2 on the same socket (plus a best-effort portmapper on 111).
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"ssh-bridge-v5/peripheral/nfs/nfsd"
)

func main() {
	var cfg nfsd.Config
	flag.StringVar(&cfg.Root, "root", "", "export root directory")
	flag.StringVar(&cfg.Alias, "alias", "/share", "export alias")
	flag.IntVar(&cfg.UID, "uid", 0, "export uid")
	flag.IntVar(&cfg.GID, "gid", 0, "export gid")
	flag.StringVar(&cfg.Bind, "bind", "0.0.0.0", "listen address")
	flag.IntVar(&cfg.Port, "port", 2049, "NFS/MOUNT port (TCP+UDP)")
	flag.IntVar(&cfg.PortmapPort, "portmap", 111, "portmapper port (0 disables)")
	flag.Parse()
	if cfg.Root == "" {
		fmt.Fprintln(os.Stderr, "usage: eadk-nfsd -root <dir> [-alias /share] [-uid 0] [-gid 0] [-bind 0.0.0.0] [-port 2049]")
		os.Exit(2)
	}
	srv, err := nfsd.New(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "eadk-nfsd init failed:", err)
		os.Exit(1)
	}
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		close(stop)
	}()
	if err := srv.ListenAndServe(stop); err != nil {
		fmt.Fprintln(os.Stderr, "eadk-nfsd failed:", err)
		os.Exit(1)
	}
}
