package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
)

const backupMagic = "CSBACKUP1"
const chunkSize = 1 << 20

func backupCipher(raw string) (cipher.AEAD, error) {
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return nil, errors.New("COMICSHELF_BACKUP_KEY must contain 64 hexadecimal characters")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func sealBackup(dst io.Writer, src io.Reader, key string) error {
	a, err := backupCipher(key)
	if err != nil {
		return err
	}
	prefix := make([]byte, 8)
	if _, err = rand.Read(prefix); err != nil {
		return err
	}
	header := append([]byte(backupMagic), prefix...)
	if _, err = dst.Write(header); err != nil {
		return err
	}
	buf := make([]byte, chunkSize)
	for seq := uint32(0); ; seq++ {
		n, e := io.ReadFull(src, buf)
		if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
			return e
		}
		nonce := binary.BigEndian.AppendUint32(append([]byte(nil), prefix...), seq)
		sealed := a.Seal(nil, nonce, buf[:n], header)
		if err = binary.Write(dst, binary.BigEndian, uint32(len(sealed))); err != nil {
			return err
		}
		if _, err = dst.Write(sealed); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if seq == ^uint32(0) {
			return errors.New("backup too large")
		}
	}
}
func openBackup(dst io.Writer, src io.Reader, key string) error {
	a, err := backupCipher(key)
	if err != nil {
		return err
	}
	header := make([]byte, len(backupMagic)+8)
	if _, err = io.ReadFull(src, header); err != nil {
		return errors.New("incomplete backup header")
	}
	if string(header[:len(backupMagic)]) != backupMagic {
		return errors.New("unsupported backup format")
	}
	prefix := header[len(backupMagic):]
	for seq := uint32(0); ; seq++ {
		var length uint32
		if err = binary.Read(src, binary.BigEndian, &length); err != nil {
			return errors.New("truncated backup")
		}
		if length < uint32(a.Overhead()) || length > chunkSize+uint32(a.Overhead()) {
			return errors.New("invalid backup chunk")
		}
		sealed := make([]byte, length)
		if _, err = io.ReadFull(src, sealed); err != nil {
			return errors.New("truncated backup chunk")
		}
		nonce := binary.BigEndian.AppendUint32(append([]byte(nil), prefix...), seq)
		plain, e := a.Open(nil, nonce, sealed, header)
		if e != nil {
			return errors.New("backup authentication failed: wrong key or corrupted file")
		}
		if len(plain) == 0 {
			var extra [1]byte
			n, e := src.Read(extra[:])
			if n != 0 || e != io.EOF {
				return errors.New("unexpected trailing backup data")
			}
			return nil
		}
		if _, err = dst.Write(plain); err != nil {
			return err
		}
		if seq == ^uint32(0) {
			return errors.New("backup too large")
		}
	}
}
