(in-package #:cl-user)
(declaim (optimize (speed 3) (safety 1) (debug 1)))

(declaim (inline lift-value))
(defun lift-value (i)
  (declare (type (unsigned-byte 32) i))
  (logand #x7fffffff (+ 7 (* 3 i))))

(defun sum-to (n seed)
  (declare (type fixnum n seed))
  (loop with x of-type fixnum = seed
        for i of-type fixnum downfrom n above 0
        do (incf x i)
        finally (return x)))

(defun mix (n seed)
  (declare (type fixnum n) (type (unsigned-byte 31) seed))
  (loop with x of-type (unsigned-byte 31) = seed
        repeat n
        do (setf x (logand #x7fffffff
                           (+ 1013904223 (* 1664525 (logxor x (ash x -13))))))
        finally (return x)))

(defun pipeline (n seed)
  (declare (type fixnum n seed))
  (loop with acc of-type fixnum = 0
        for i of-type fixnum from seed below (+ seed n)
        for v = (lift-value i)
        when (< (logand v 7) 3) do (incf acc v)
        finally (return acc)))

(defun damp (n seed)
  (declare (type fixnum n seed))
  (loop with x of-type double-float = (float seed 1d0)
        for i of-type fixnum downfrom n above 0
        do (setf x (* (+ x (logand i 255)) 0.9999997d0))
        finally (return (sb-kernel:double-float-bits x))))

(defun visit (n seed)
  (declare (type fixnum n seed))
  (let ((xs (make-array n :element-type '(signed-byte 64))))
    (dotimes (i n) (setf (aref xs i) (lift-value (+ seed i))))
    (loop with a of-type fixnum = 0
          for i of-type fixnum downfrom n above 0
          for v = (the (unsigned-byte 31) (aref xs (logand (* 17 i) (1- n))))
          do (setf a (logand #x7fffffff (logxor (+ a v) i)))
          finally (return a))))

;; A node caches its successor when first requested.
(defstruct (nat (:constructor nat (head))) (head 0 :type fixnum) tail)
(defun nat-next (s)
  (or (nat-tail s) (setf (nat-tail s) (nat (1+ (nat-head s))))))

(defun prefix-sum (n seed)
  (declare (type fixnum n seed))
  (let ((xs (loop repeat n for s = (nat seed) then (nat-next s)
                  collect (nat-head s))))
    (reduce #'+ xs :initial-value 0)))

(defun run-job (job n seed)
  (ecase job
    (0 seed)
    (1 (sum-to n seed))
    (2 (mix n seed))
    (3 (pipeline n seed))
    (4 (damp n seed))
    (5 (visit n seed))
    (6 (loop for s from seed below (+ seed 16) sum (prefix-sum n s)))))

(defun main ()
  (loop for line = (read-line *standard-input* nil)
        while line do
          (multiple-value-bind (job j) (parse-integer line :junk-allowed t)
            (multiple-value-bind (n k) (parse-integer line :start j :junk-allowed t)
              (write-line (write-to-string (run-job job n (parse-integer line :start k))))
              (finish-output)))))
