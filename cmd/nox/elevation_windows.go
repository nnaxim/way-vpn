package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/windows"
)

// Only the network helper runs elevated. ShellExecute cannot inherit Electron's
// stdio, so bridge it over a one-use, authenticated loopback connection.
func runDesktopTun(args []string) error {
	if len(args) == 3 && args[0] == "--elevated" {
		return elevatedTun(args[1], args[2])
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		return serveTun(args, os.Stdin, os.Stdout)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer listener.Close()
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return err
	}
	secret := hex.EncodeToString(key)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	params := fmt.Sprintf("tun-helper --elevated %d %s", listener.Addr().(*net.TCPAddr).Port, secret)
	ptr := windows.StringToUTF16Ptr
	err = windows.ShellExecute(0, ptr("runas"), ptr(exe), ptr(params), ptr(filepath.Dir(exe)), windows.SW_HIDE)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return errors.New("запрос прав администратора отменён")
	}
	if err != nil {
		return fmt.Errorf("UAC: %w", err)
	}
	listener.SetDeadline(time.Now().Add(20 * time.Second))
	c, err := listener.AcceptTCP()
	if err != nil {
		return err
	}
	defer c.Close()
	listener.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	auth := make([]byte, len(secret))
	if _, err = io.ReadFull(c, auth); err != nil || string(auth) != secret {
		return errors.New("не удалось подтвердить запуск TUN")
	}
	if err = json.NewEncoder(c).Encode(args); err != nil {
		return err
	}
	c.SetDeadline(time.Time{})
	go func() { io.Copy(io.Discard, os.Stdin); c.CloseWrite() }()
	reader := bufio.NewReader(c)
	line, err := reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("TUN: %w", err)
	}
	if line != "READY\n" {
		return errors.New(line)
	}
	fmt.Print(line)
	tail, err := io.ReadAll(io.LimitReader(reader, 4096))
	if len(tail) != 0 {
		return errors.New(string(tail))
	}
	return err
}

func elevatedTun(port, secret string) error {
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || len(secret) != 64 || !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("invalid UAC session")
	}
	c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", port), 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = io.WriteString(c, secret); err != nil {
		return err
	}
	var endpoints []string
	if err = json.NewDecoder(io.LimitReader(c, 65536)).Decode(&endpoints); err != nil {
		return err
	}
	c.SetDeadline(time.Time{})
	if err = serveTun(endpoints, c, c); err != nil {
		fmt.Fprintln(c, err)
	}
	return err
}
